package dict

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DeltaOp 表示一条词频或自定义短语的增量同步操作（Go 桌面端与 Android 端 JSON 字段严格对齐）。
type DeltaOp struct {
	Seq         int64  `json:"seq,omitempty"`
	Kind        string `json:"kind"` // "freq" | "phrase"
	Source      string `json:"source,omitempty"`
	Code        string `json:"code"`
	Word        string `json:"word"`
	Bonus       int    `json:"bonus,omitempty"`
	Pinned      bool   `json:"pinned,omitempty"`
	Deleted     bool   `json:"deleted,omitempty"`
	UpdatedAtMs int64  `json:"updated_at_ms"`
}

func (d *Dictionary) initSyncStoreLocked() {
	d.syncLogPath = filepath.Join(d.userDataDir, "sync_oplog.jsonl")
	d.syncOps = nil
	d.syncSeq = 0

	f, err := os.Open(d.syncLogPath)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var op DeltaOp
		if json.Unmarshal([]byte(line), &op) == nil && op.Seq > 0 {
			d.syncOps = append(d.syncOps, op)
			if op.Seq > d.syncSeq {
				d.syncSeq = op.Seq
			}
		}
	}
	// 启动时顺带压缩历史重复 oplog，避免长期运行后内存与磁盘膨胀
	if len(d.syncOps) > 0 {
		compacted := compactOps(d.syncOps)
		if len(compacted) < len(d.syncOps) {
			d.syncOps = compacted
			d.rewriteSyncLogLocked()
		}
	}
}

func (d *Dictionary) appendSyncOpLocked(op DeltaOp) {
	d.syncSeq++
	op.Seq = d.syncSeq
	if op.UpdatedAtMs <= 0 {
		op.UpdatedAtMs = time.Now().UnixMilli()
	}
	d.syncOps = append(d.syncOps, op)

	// 定期压缩内存/磁盘中的重复旧条目，防止长期运行后 oplog 无限膨胀
	if len(d.syncOps) > 6000 {
		d.syncOps = compactOps(d.syncOps)
		d.rewriteSyncLogLocked()
		return
	}
	if d.syncLogPath == "" {
		return
	}
	raw, err := json.Marshal(op)
	if err != nil {
		return
	}
	_ = os.MkdirAll(d.userDataDir, 0o755)
	f, err := os.OpenFile(d.syncLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
}

func (d *Dictionary) rewriteSyncLogLocked() {
	if d.syncLogPath == "" {
		return
	}
	_ = os.MkdirAll(d.userDataDir, 0o755)
	tmp := d.syncLogPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, op := range d.syncOps {
		if raw, err := json.Marshal(op); err == nil {
			_, _ = w.Write(raw)
			_ = w.WriteByte('\n')
		}
	}
	_ = w.Flush()
	_ = f.Close()
	_ = os.Rename(tmp, d.syncLogPath)
}

func opKey(op DeltaOp) string {
	if op.Kind == "phrase" {
		return "phrase|" + strings.ToLower(op.Code) + "|" + op.Word
	}
	return "freq|" + op.Source + "|" + strings.ToLower(op.Code) + "|" + op.Word
}

func compactOps(ops []DeltaOp) []DeltaOp {
	latestIdx := make(map[string]int, len(ops))
	for i, op := range ops {
		latestIdx[opKey(op)] = i
	}
	out := make([]DeltaOp, 0, len(latestIdx))
	for i, op := range ops {
		if latestIdx[opKey(op)] == i {
			out = append(out, op)
		}
	}
	return out
}

// mergeExportOps 合并同一 key 的导出条目，确保非删除词频取 max(Bonus) 且不降级已有高分。
func mergeExportOps(ops []DeltaOp) []DeltaOp {
	if len(ops) <= 1 {
		return ops
	}
	idxByKey := make(map[string]int, len(ops))
	out := make([]DeltaOp, 0, len(ops))
	for _, op := range ops {
		k := opKey(op)
		if pos, exists := idxByKey[k]; exists {
			prev := out[pos]
			if !prev.Deleted && !op.Deleted {
				if prev.Bonus > op.Bonus {
					op.Bonus = prev.Bonus
				}
				if prev.Pinned {
					op.Pinned = true
				}
				if prev.UpdatedAtMs > op.UpdatedAtMs {
					op.UpdatedAtMs = prev.UpdatedAtMs
				}
				if prev.Seq > op.Seq {
					op.Seq = prev.Seq
				}
			}
			out[pos] = op
			continue
		}
		idxByKey[k] = len(out)
		out = append(out, op)
	}
	return out
}

// wordToFullPinyinLocked 将桌面端多字中文词（2~6 字）按单字拼音表映射为无分隔全拼，
// 用于把电脑五笔打熟的常用词同步为手机端拼音词频；单字不派生以免污染单音节排序。
func (d *Dictionary) wordToFullPinyinLocked(word string) string {
	runes := []rune(strings.TrimSpace(word))
	if len(runes) < 2 || len(runes) > 6 {
		return ""
	}
	var sb strings.Builder
	for _, r := range runes {
		pyRaw, _ := d.lookupCharToPinyinLocked(string(r))
		py := strings.ToLower(strings.TrimSpace(pyRaw))
		if py == "" {
			return ""
		}
		for i := 0; i < len(py); i++ {
			if py[i] < 'a' || py[i] > 'z' {
				return ""
			}
		}
		sb.WriteString(py)
	}
	return sb.String()
}

// SyncSeq 返回桌面端当前单调递增的变更流水号。
func (d *Dictionary) SyncSeq() int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.syncSeq
}

// HasSyncableData 判断本机是否已有可同步的词频（含多字五笔熟词派生）或自定义短语。
func (d *Dictionary) HasSyncableData() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, secName := range []string{"pinyin", "english", "phrase", "command", "bigram"} {
		for _, bucket := range d.userFreq[secName] {
			if len(bucket) > 0 {
				return true
			}
		}
	}
	for _, bucket := range d.userFreq["wubi"] {
		for word, bonus := range bucket {
			if bonus > 0 && d.wordToFullPinyinLocked(word) != "" {
				return true
			}
		}
	}
	for _, list := range d.phraseMap {
		if len(list) > 0 {
			return true
		}
	}
	return false
}

// ExportDelta 导出 seq > sinceSeq 的压缩后增量操作列表。
// 当 excludeWubi=true 时不直接发送 wubi 编码，而是把多字五笔熟词自动派生为 pinyin 词频发给安卓端。
func (d *Dictionary) ExportDelta(sinceSeq int64, excludeWubi bool) ([]DeltaOp, int64) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	raw := make([]DeltaOp, 0, 32)
	for _, op := range d.syncOps {
		if op.Seq <= sinceSeq {
			continue
		}
		if excludeWubi && op.Kind == "freq" && op.Source == "wubi" {
			if !op.Deleted && op.Bonus > 0 {
				if pyCode := d.wordToFullPinyinLocked(op.Word); pyCode != "" {
					raw = append(raw, DeltaOp{
						Seq:         op.Seq,
						Kind:        "freq",
						Source:      "pinyin",
						Code:        pyCode,
						Word:        op.Word,
						Bonus:       op.Bonus,
						Pinned:      op.Pinned,
						UpdatedAtMs: op.UpdatedAtMs,
					})
				}
			}
			continue
		}
		raw = append(raw, op)
	}
	return mergeExportOps(raw), d.syncSeq
}

// ExportFullSnapshot 导出当前全量用户词频与自定义短语快照（供新手机首次配对使用）。
func (d *Dictionary) ExportFullSnapshot(excludeWubi bool) ([]DeltaOp, int64) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	nowMs := time.Now().UnixMilli()
	out := make([]DeltaOp, 0, 256)
	sections := []string{"pinyin", "english", "phrase", "command", "bigram"}
	if !excludeWubi {
		sections = append([]string{"wubi"}, sections...)
	}
	for _, secName := range sections {
		sec := d.userFreq[secName]
		for code, words := range sec {
			for word, bonus := range words {
				if bonus <= 0 {
					continue
				}
				out = append(out, DeltaOp{
					Kind:        "freq",
					Source:      secName,
					Code:        code,
					Word:        word,
					Bonus:       bonus,
					UpdatedAtMs: nowMs,
				})
			}
		}
	}
	if excludeWubi {
		for _, words := range d.userFreq["wubi"] {
			for word, bonus := range words {
				if bonus <= 0 {
					continue
				}
				if pyCode := d.wordToFullPinyinLocked(word); pyCode != "" {
					out = append(out, DeltaOp{
						Kind:        "freq",
						Source:      "pinyin",
						Code:        pyCode,
						Word:        word,
						Bonus:       bonus,
						UpdatedAtMs: nowMs,
					})
				}
			}
		}
	}
	for abbr, list := range d.phraseMap {
		for _, content := range list {
			out = append(out, DeltaOp{
				Kind:        "phrase",
				Code:        abbr,
				Word:        content,
				UpdatedAtMs: nowMs,
			})
		}
	}
	return mergeExportOps(out), d.syncSeq
}

// MergeDelta 合并来自局域网手机端的增量词频与自定义短语（CRDT max(bonus) + LWW 墓碑）。
func (d *Dictionary) MergeDelta(ops []DeltaOp) int {
	if len(ops) == 0 {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	applied := 0
	phrasesChanged := false
	freqChanged := false

	for _, op := range ops {
		ck := strings.ToLower(strings.TrimSpace(op.Code))
		word := strings.TrimSpace(op.Word)
		if ck == "" || word == "" {
			continue
		}

		switch op.Kind {
		case "freq":
			// 保护桌面端五笔词频不被安卓端写入或删除
			if op.Source == "wubi" {
				continue
			}
			sec, ok := d.userFreq[op.Source]
			if !ok {
				continue
			}
			if op.Deleted {
				if bucket := sec[ck]; bucket != nil {
					if _, exists := bucket[word]; exists {
						delete(bucket, word)
						freqChanged = true
						applied++
						d.appendSyncOpLocked(DeltaOp{
							Kind:        "freq",
							Source:      op.Source,
							Code:        ck,
							Word:        word,
							Deleted:     true,
							UpdatedAtMs: op.UpdatedAtMs,
						})
					}
				}
				continue
			}

			bonus := op.Bonus
			if bonus < 0 {
				bonus = 0
			}
			if bonus > maxUserFreqBonus {
				bonus = maxUserFreqBonus
			}
			if sec[ck] == nil {
				sec[ck] = make(map[string]int)
			}
			cur := sec[ck][word]
			if bonus > cur {
				sec[ck][word] = bonus
				freqChanged = true
				applied++
				d.appendSyncOpLocked(DeltaOp{
					Kind:        "freq",
					Source:      op.Source,
					Code:        ck,
					Word:        word,
					Bonus:       bonus,
					Pinned:      op.Pinned,
					UpdatedAtMs: op.UpdatedAtMs,
				})
			}

		case "phrase":
			if op.Deleted {
				list := d.phraseMap[ck]
				filtered := list[:0]
				removed := false
				for _, item := range list {
					if item == word {
						removed = true
						continue
					}
					filtered = append(filtered, item)
				}
				if removed {
					if len(filtered) == 0 {
						delete(d.phraseMap, ck)
					} else {
						d.phraseMap[ck] = filtered
					}
					phrasesChanged = true
					applied++
					d.appendSyncOpLocked(DeltaOp{
						Kind:        "phrase",
						Code:        ck,
						Word:        word,
						Deleted:     true,
						UpdatedAtMs: op.UpdatedAtMs,
					})
				}
				continue
			}

			exists := false
			for _, item := range d.phraseMap[ck] {
				if item == word {
					exists = true
					break
				}
			}
			if !exists {
				d.phraseMap[ck] = append(d.phraseMap[ck], word)
				phrasesChanged = true
				applied++
				d.appendSyncOpLocked(DeltaOp{
					Kind:        "phrase",
					Code:        ck,
					Word:        word,
					UpdatedAtMs: op.UpdatedAtMs,
				})
			}
		}
	}

	if freqChanged {
		d.scheduleSaveUserDictLocked()
	}
	if phrasesChanged {
		d.writePhrasesFileLocked()
	}
	return applied
}

func (d *Dictionary) writePhrasesFileLocked() {
	if d.phrasesPath == "" {
		return
	}
	var sb strings.Builder
	sb.WriteString("# Qin书输入法自定义短语配置文件 (自动局域网增量同步合并)\n")
	for abbr, list := range d.phraseMap {
		for _, content := range list {
			sb.WriteString(abbr)
			sb.WriteByte('=')
			sb.WriteString(content)
			sb.WriteByte('\n')
		}
	}
	_ = os.MkdirAll(d.userDataDir, 0o755)
	tmp := d.phrasesPath + ".tmp"
	if os.WriteFile(tmp, []byte(sb.String()), 0o644) == nil {
		_ = os.Rename(tmp, d.phrasesPath)
	}
}
