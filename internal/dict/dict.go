package dict

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"qinshu/internal/fuzzy"
)

// Candidate 表示一条候选项。
type Candidate struct {
	Text     string
	Code     string
	Source   string // "wubi" | "pinyin" | "english" | "command" | "phrase"
	Score    float64
	Hint     string // 反查提示，例如 "五:khlg"、"拼:zhong"、"短语"
	Composed bool   // 是否由多词动态拼接的整句候选
	Segments []string
}

// Stats 词库统计信息。
type Stats struct {
	WubiKeys       int
	WubiEntries    int
	PinyinKeys     int
	PinyinEntries  int
	EnglishEntries int
	PhraseEntries  int
	UserEntries    int
}

type wordEntry struct {
	word   string
	weight int
}

type initEntry struct {
	word    string
	weight  int
	fullKey string
}

var phraseWeekdays = []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

// Dictionary 管理五笔86、拼音（含简拼、模糊音与整句组词）、英文词库、自定义短语及异步防抖用户动态词频。
// 内置只读大词库通过 desktop_dict.qdict 只读 mmap 按页映射（零 Go 堆常驻），个人扩充与学习数据在轻量 map 中实时叠加。
type Dictionary struct {
	mu sync.RWMutex

	dataDir      string // 只读内置词库目录
	userDataDir  string // 可写用户数据目录
	userDictPath string
	phrasesPath  string

	base              *desktopDict // 只读 mmap 内置词库
	wubiExtra         map[string][]wordEntry
	wubiExtraKeys     []string
	pinyinExtra       map[string][]wordEntry
	pinyinExtraKeys   []string
	initExtra         map[string][]initEntry
	englishExtra      []wordEntry // 仅当 mmap 缓存无法构建时的兜底内存英文词表
	phraseMap         map[string][]string
	wordToWubiExtra   map[string]string
	charToPinyinExtra map[string]string

	// source -> code -> word -> bonus
	userFreq map[string]map[string]map[string]int

	saveTimer *time.Timer
	saveDirty bool

	syncLogPath string
	syncSeq     int64
	syncOps     []DeltaOp
}

// New 创建并加载词库实例（便携模式：内置词库与用户数据同目录）。
func New(dataDir string) *Dictionary {
	return NewWithUserDir(dataDir, dataDir)
}

// NewWithUserDir 创建词库实例，支持只读安装目录与可写 %APPDATA% 用户目录分离。
func NewWithUserDir(systemDataDir, userDataDir string) *Dictionary {
	if userDataDir == "" {
		userDataDir = systemDataDir
	}
	_ = os.MkdirAll(userDataDir, 0o755)
	userPhrases := filepath.Join(userDataDir, "phrases.txt")
	if userDataDir != systemDataDir {
		if _, err := os.Stat(userPhrases); os.IsNotExist(err) {
			if seed, err2 := os.ReadFile(filepath.Join(systemDataDir, "phrases.txt")); err2 == nil {
				_ = os.WriteFile(userPhrases, seed, 0o644)
			}
		}
	}
	d := &Dictionary{
		dataDir:           systemDataDir,
		userDataDir:       userDataDir,
		userDictPath:      filepath.Join(userDataDir, "user_dict.json"),
		phrasesPath:       userPhrases,
		wubiExtra:         make(map[string][]wordEntry),
		pinyinExtra:       make(map[string][]wordEntry),
		initExtra:         make(map[string][]initEntry),
		phraseMap:         make(map[string][]string),
		wordToWubiExtra:   make(map[string]string),
		charToPinyinExtra: make(map[string]string),
		userFreq: map[string]map[string]map[string]int{
			"wubi":    make(map[string]map[string]int),
			"pinyin":  make(map[string]map[string]int),
			"english": make(map[string]map[string]int),
			"phrase":  make(map[string]map[string]int),
			"command": make(map[string]map[string]int),
			"bigram":  make(map[string]map[string]int),
		},
	}
	d.Reload()
	return d
}

// Close 刷新待落盘用户词频并释放只读 mmap 词库句柄。
func (d *Dictionary) Close() {
	d.FlushUserDict()
	d.mu.Lock()
	if d.base != nil {
		d.base.close()
		d.base = nil
	}
	d.mu.Unlock()
}

// PhrasesPath 返回自定义短语文件路径。
func (d *Dictionary) PhrasesPath() string {
	return d.phrasesPath
}

// UserPinyinEntry 表示用户在设置窗口里添加的一条个人拼音词条。
type UserPinyinEntry struct {
	Word   string
	Pinyin string
	Weight int
}

func normalizeUserPinyinCode(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parseUserPinyinLine(line string) (UserPinyinEntry, bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return UserPinyinEntry{}, false
	}
	cols := strings.FieldsFunc(line, func(r rune) bool { return r == '\t' || r == ' ' })
	if len(cols) < 2 {
		return UserPinyinEntry{}, false
	}
	weight := 3000
	if len(cols) >= 3 {
		if w, err := strconv.Atoi(cols[2]); err == nil {
			weight = w
		}
	}
	code := normalizeUserPinyinCode(cols[1])
	if code == "" {
		return UserPinyinEntry{}, false
	}
	return UserPinyinEntry{Word: strings.TrimSpace(cols[0]), Pinyin: code, Weight: weight}, true
}

func (d *Dictionary) userPinyinPath() string {
	return filepath.Join(d.userDataDir, "pinyin_extra.txt")
}

func (d *Dictionary) readUserPinyinEntriesLocked() []UserPinyinEntry {
	f, err := os.Open(d.userPinyinPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []UserPinyinEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if e, ok := parseUserPinyinLine(sc.Text()); ok && e.Word != "" {
			out = append(out, e)
		}
	}
	if err := sc.Err(); err != nil {
		return nil
	}
	return out
}

func (d *Dictionary) writeUserPinyinEntriesLocked(entries []UserPinyinEntry) error {
	if err := os.MkdirAll(d.userDataDir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Qin书个人常用词库：每行 词语<TAB>拼音<TAB>权重\n")
	for _, e := range entries {
		b.WriteString(e.Word)
		b.WriteByte('\t')
		b.WriteString(e.Pinyin)
		b.WriteByte('\t')
		b.WriteString(strconv.Itoa(e.Weight))
		b.WriteByte('\n')
	}
	return os.WriteFile(d.userPinyinPath(), []byte(b.String()), 0o644)
}

// UserPinyinEntries 返回个人常用词库中的全部词条。
func (d *Dictionary) UserPinyinEntries() []UserPinyinEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.readUserPinyinEntriesLocked()
}

// AddPinyinEntry 添加或更新一条个人拼音词条，并立即重载词库。
func (d *Dictionary) AddPinyinEntry(word, pinyin string, weight int) error {
	word = strings.TrimSpace(word)
	code := normalizeUserPinyinCode(pinyin)
	if word == "" || code == "" {
		return fmt.Errorf("词语和拼音都不能为空")
	}
	if weight <= 0 {
		weight = 3000
	}
	if weight > 15000 {
		weight = 15000
	}
	d.mu.Lock()
	entries := d.readUserPinyinEntriesLocked()
	kept := make([]UserPinyinEntry, 0, len(entries)+1)
	for _, e := range entries {
		if e.Word == word && e.Pinyin == code {
			continue
		}
		kept = append(kept, e)
	}
	kept = append(kept, UserPinyinEntry{Word: word, Pinyin: code, Weight: weight})
	err := d.writeUserPinyinEntriesLocked(kept)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.Reload()
	return nil
}

// RemovePinyinEntry 删除一条个人拼音词条，并立即重载词库。
func (d *Dictionary) RemovePinyinEntry(word, pinyin string) error {
	word = strings.TrimSpace(word)
	code := normalizeUserPinyinCode(pinyin)
	d.mu.Lock()
	entries := d.readUserPinyinEntriesLocked()
	kept := make([]UserPinyinEntry, 0, len(entries))
	for _, e := range entries {
		if e.Word == word && e.Pinyin == code {
			continue
		}
		kept = append(kept, e)
	}
	err := d.writeUserPinyinEntriesLocked(kept)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.Reload()
	return nil
}

// UserWubiEntry 表示用户在设置窗口里添加的一条个人五笔词条。
type UserWubiEntry struct {
	Word   string
	Code   string
	Weight int
}

const (
	// DefaultUserWubiWeight 个人五笔词默认权重，高于内置五笔码表最大权重（5000），
	// 保证个人词默认排在同码候选首位。
	DefaultUserWubiWeight = 6000
	maxUserWubiWeight     = 15000
)

// NormalizeUserWubiCode 校验并规范化 86 版五笔编码：仅允许 1~4 个字母 a~y
// （z 为通配反查键，不能出现在编码中）。
func NormalizeUserWubiCode(s string) (string, bool) {
	code := strings.ToLower(strings.TrimSpace(s))
	if len(code) == 0 || len(code) > 4 {
		return "", false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < 'a' || code[i] >= 'z' {
			return "", false
		}
	}
	return code, true
}

// parseUserWubiLine 解析个人五笔词库行，格式与内置码表一致：五笔编码<TAB>词语<TAB>权重。
func parseUserWubiLine(line string) (UserWubiEntry, bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return UserWubiEntry{}, false
	}
	cols := strings.Fields(line)
	if len(cols) < 2 {
		return UserWubiEntry{}, false
	}
	weight := 100
	if len(cols) >= 3 {
		if w, err := strconv.Atoi(cols[2]); err == nil {
			weight = w
		}
	}
	code := strings.ToLower(cols[0])
	if code == "" {
		return UserWubiEntry{}, false
	}
	return UserWubiEntry{Word: cols[1], Code: code, Weight: weight}, true
}

func (d *Dictionary) userWubiPath() string {
	return filepath.Join(d.userDataDir, "wubi86_extra.txt")
}

// readUserWubiEntriesLocked 读取个人五笔词库，并按「编码+词语」去重（保留最大权重，与 Reload 的去重规则一致）。
// 文件不存在时返回空列表；其他读取错误原样返回，避免后续写入时误清空已有词库。
func (d *Dictionary) readUserWubiEntriesLocked() ([]UserWubiEntry, error) {
	f, err := os.Open(d.userWubiPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []UserWubiEntry
	best := make(map[string]int)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		e, ok := parseUserWubiLine(sc.Text())
		if !ok || e.Word == "" {
			continue
		}
		key := e.Code + "\x00" + e.Word
		if idx, exists := best[key]; exists {
			if e.Weight > out[idx].Weight {
				out[idx].Weight = e.Weight
			}
			continue
		}
		best[key] = len(out)
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *Dictionary) writeUserWubiEntriesLocked(entries []UserWubiEntry) error {
	if err := os.MkdirAll(d.userDataDir, 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Qin书个人五笔词库：每行 五笔编码<TAB>词语<TAB>权重\n")
	for _, e := range entries {
		b.WriteString(e.Code)
		b.WriteByte('\t')
		b.WriteString(e.Word)
		b.WriteByte('\t')
		b.WriteString(strconv.Itoa(e.Weight))
		b.WriteByte('\n')
	}
	return os.WriteFile(d.userWubiPath(), []byte(b.String()), 0o644)
}

// UserWubiEntries 返回个人五笔词库中的全部词条。
func (d *Dictionary) UserWubiEntries() []UserWubiEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	entries, _ := d.readUserWubiEntriesLocked()
	return entries
}

// AddWubiEntry 添加或更新一条个人五笔词条，并立即重载词库。
func (d *Dictionary) AddWubiEntry(word, code string, weight int) error {
	word = strings.TrimSpace(word)
	if word == "" || strings.ContainsAny(word, " \t\r\n") {
		return fmt.Errorf("词语不能为空且不能包含空格")
	}
	norm, ok := NormalizeUserWubiCode(code)
	if !ok {
		return fmt.Errorf("五笔编码须为 1~4 个字母（a~y，不含通配键 z）")
	}
	if weight <= 0 {
		weight = DefaultUserWubiWeight
	}
	if weight > maxUserWubiWeight {
		weight = maxUserWubiWeight
	}
	d.mu.Lock()
	entries, err := d.readUserWubiEntriesLocked()
	if err != nil {
		d.mu.Unlock()
		return fmt.Errorf("读取个人五笔词库失败: %w", err)
	}
	kept := make([]UserWubiEntry, 0, len(entries)+1)
	for _, e := range entries {
		if e.Word == word && e.Code == norm {
			continue
		}
		kept = append(kept, e)
	}
	kept = append(kept, UserWubiEntry{Word: word, Code: norm, Weight: weight})
	err = d.writeUserWubiEntriesLocked(kept)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.Reload()
	return nil
}

// RemoveWubiEntry 删除一条个人五笔词条，并立即重载词库。
func (d *Dictionary) RemoveWubiEntry(word, code string) error {
	word = strings.TrimSpace(word)
	norm, ok := NormalizeUserWubiCode(code)
	if !ok {
		return fmt.Errorf("五笔编码须为 1~4 个字母（a~y，不含通配键 z）")
	}
	d.mu.Lock()
	entries, err := d.readUserWubiEntriesLocked()
	if err != nil {
		d.mu.Unlock()
		return fmt.Errorf("读取个人五笔词库失败: %w", err)
	}
	kept := make([]UserWubiEntry, 0, len(entries))
	for _, e := range entries {
		if e.Word == word && e.Code == norm {
			continue
		}
		kept = append(kept, e)
	}
	err = d.writeUserWubiEntriesLocked(kept)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.Reload()
	return nil
}

// Stats 返回当前已加载词库的条目统计。
func (d *Dictionary) Stats() Stats {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var s Stats
	if d.base != nil {
		s.WubiKeys = int(d.base.wubiKeyCount)
		s.WubiEntries = d.base.wubiEntries
		s.PinyinKeys = int(d.base.pyKeyCount)
		s.PinyinEntries = d.base.pyEntries
		s.EnglishEntries = int(d.base.enCount)
	}
	for k, list := range d.wubiExtra {
		if d.base == nil {
			s.WubiKeys++
		} else if _, _, ok := d.base.findKeyBucket(d.base.wubiKeyCount, d.base.wubiKeyOff, k); !ok {
			s.WubiKeys++
		}
		s.WubiEntries += len(list)
	}
	for k, list := range d.pinyinExtra {
		if d.base == nil {
			s.PinyinKeys++
		} else if _, _, ok := d.base.findKeyBucket(d.base.pyKeyCount, d.base.pyKeyOff, k); !ok {
			s.PinyinKeys++
		}
		s.PinyinEntries += len(list)
	}
	if len(d.englishExtra) > 0 {
		s.EnglishEntries += len(d.englishExtra)
	}
	for _, list := range d.phraseMap {
		s.PhraseEntries += len(list)
	}
	for _, sec := range d.userFreq {
		for _, bucket := range sec {
			s.UserEntries += len(bucket)
		}
	}
	return s
}

// Reload 重新加载全部内置词库（优先只读 mmap 缓存）、扩展词库、自定义短语与用户词频。
func (d *Dictionary) Reload() {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.base != nil {
		d.base.close()
		d.base = nil
	}
	d.wubiExtra = make(map[string][]wordEntry)
	d.wubiExtraKeys = nil
	d.pinyinExtra = make(map[string][]wordEntry)
	d.pinyinExtraKeys = nil
	d.initExtra = make(map[string][]initEntry)
	d.englishExtra = nil
	d.phraseMap = make(map[string][]string)
	d.wordToWubiExtra = make(map[string]string)
	d.charToPinyinExtra = make(map[string]string)

	if dd, err := openOrBuildDesktopDict(d.dataDir, d.userDataDir); err == nil {
		d.base = dd
	} else {
		// 缓存目录不可写或被其他进程锁定时平滑回退至纯内存加载
		d.loadWubiExtra(filepath.Join(d.dataDir, "wubi86.txt"))
		d.loadPinyinExtra(filepath.Join(d.dataDir, "pinyin.txt"))
		d.loadEnglishExtra(filepath.Join(d.dataDir, "english.txt"))
	}

	d.loadWubiExtra(filepath.Join(d.userDataDir, "wubi86_extra.txt"))
	d.loadPinyinExtra(filepath.Join(d.userDataDir, "pinyin_extra.txt"))
	d.loadPhrases(d.phrasesPath)
	d.loadUserDict()
	d.initSyncStoreLocked()

	d.wubiExtraKeys = make([]string, 0, len(d.wubiExtra))
	for k, list := range d.wubiExtra {
		d.wubiExtra[k] = dedupSortWordSlice(list)
		d.wubiExtraKeys = append(d.wubiExtraKeys, k)
	}
	sort.Strings(d.wubiExtraKeys)

	d.pinyinExtraKeys = make([]string, 0, len(d.pinyinExtra))
	for k, list := range d.pinyinExtra {
		d.pinyinExtra[k] = dedupSortWordSlice(list)
		d.pinyinExtraKeys = append(d.pinyinExtraKeys, k)
	}
	sort.Strings(d.pinyinExtraKeys)

	for k, list := range d.initExtra {
		d.initExtra[k] = dedupSortInitSlice(list, maxDesktopInitialsEntries)
	}

	if len(d.englishExtra) > 0 {
		dedup := dedupWordEntries(d.englishExtra)
		sort.Slice(dedup, func(i, j int) bool {
			li, lj := strings.ToLower(dedup[i].word), strings.ToLower(dedup[j].word)
			if li != lj {
				return li < lj
			}
			return dedup[i].word < dedup[j].word
		})
		d.englishExtra = dedup
	}
}

func dedupWordEntries(list []wordEntry) []wordEntry {
	best := make(map[string]int, len(list))
	for _, e := range list {
		if prev, ok := best[e.word]; !ok || e.weight > prev {
			best[e.word] = e.weight
		}
	}
	out := make([]wordEntry, 0, len(best))
	for w, wt := range best {
		out = append(out, wordEntry{word: w, weight: wt})
	}
	return out
}

func dedupSortInitSlice(list []initEntry, limit int) []initEntry {
	best := make(map[string]initEntry, len(list))
	for _, e := range list {
		if prev, ok := best[e.word]; !ok || e.weight > prev.weight {
			best[e.word] = e
		}
	}
	out := make([]initEntry, 0, len(best))
	for _, e := range best {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].weight != out[j].weight {
			return out[i].weight > out[j].weight
		}
		return out[i].word < out[j].word
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (d *Dictionary) loadPhrases(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var abbr, content string
		if idx := strings.IndexByte(line, '='); idx > 0 {
			abbr = strings.ToLower(strings.TrimSpace(line[:idx]))
			content = strings.TrimSpace(line[idx+1:])
		} else if idx := strings.IndexByte(line, '\t'); idx > 0 {
			abbr = strings.ToLower(strings.TrimSpace(line[:idx]))
			content = strings.TrimSpace(line[idx+1:])
		}
		if abbr != "" && content != "" {
			d.phraseMap[abbr] = append(d.phraseMap[abbr], content)
		}
	}
}

// expandPhraseVars 展开自定义短语中的动态日期/时间占位符。
func expandPhraseVars(tpl string) string {
	if !strings.Contains(tpl, "$") {
		return tpl
	}
	now := time.Now()
	repl := strings.NewReplacer(
		"$year", now.Format("2006"),
		"$month", now.Format("01"),
		"$day", now.Format("02"),
		"$hour", now.Format("15"),
		"$minute", now.Format("04"),
		"$second", now.Format("05"),
		"$weekday", phraseWeekdays[int(now.Weekday())],
	)
	return repl.Replace(tpl)
}

// QueryPhrases 查询匹配的自定义短语。
func (d *Dictionary) QueryPhrases(code string) []Candidate {
	key := strings.ToLower(strings.TrimSpace(code))
	if key == "" {
		return nil
	}
	d.mu.RLock()
	templates := d.phraseMap[key]
	userBucket := d.userFreq["phrase"][key]
	out := make([]Candidate, 0, len(templates))
	for i, tpl := range templates {
		expanded := expandPhraseVars(tpl)
		bonus := userBucket[tpl]
		if b := userBucket[expanded]; b > bonus {
			bonus = b
		}
		out = append(out, Candidate{
			Text:   expanded,
			Code:   key,
			Source: "phrase",
			Score:  float64(3500-i*10) + float64(bonus),
			Hint:   "短语",
		})
	}
	d.mu.RUnlock()
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Score > out[j].Score
	})
	return out
}

// AddPhrase 追加一条自定义短语到内存并持久化写入 data/phrases.txt。
func (d *Dictionary) AddPhrase(abbr, content string) error {
	key := strings.ToLower(strings.TrimSpace(abbr))
	val := strings.TrimSpace(content)
	if key == "" || val == "" {
		return fmt.Errorf("缩写与短语内容均不能为空")
	}
	d.mu.Lock()
	d.phraseMap[key] = append(d.phraseMap[key], val)
	d.appendSyncOpLocked(DeltaOp{Kind: "phrase", Code: key, Word: val})
	path := d.phrasesPath
	dataDir := d.userDataDir
	d.mu.Unlock()

	_ = os.MkdirAll(dataDir, 0o755)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "\n%s=%s\n", key, val)
	return err
}

func (d *Dictionary) loadWubiExtra(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		code, word, weight, ok := parseWubiLine(sc.Text())
		if !ok {
			continue
		}
		d.wubiExtra[code] = append(d.wubiExtra[code], wordEntry{word: word, weight: weight})
		if prev, exists := d.wordToWubiExtra[word]; !exists || len(code) < len(prev) {
			d.wordToWubiExtra[word] = code
		}
	}
}

func isASCIIPinyin(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '\'' || r == ' ') {
			return false
		}
	}
	return true
}

func (d *Dictionary) loadPinyinExtra(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		word, syls, weight, ok := parsePinyinLine(sc.Text())
		if !ok {
			continue
		}
		fullKey := strings.Join(syls, "")
		d.pinyinExtra[fullKey] = append(d.pinyinExtra[fullKey], wordEntry{word: word, weight: weight})

		if len(syls) >= 2 {
			var b1, b2 strings.Builder
			for _, s := range syls {
				b1.WriteByte(s[0])
				ini, _ := fuzzy.SplitInitialFinal(s)
				if ini != "" {
					b2.WriteString(ini)
				} else {
					b2.WriteByte(s[0])
				}
			}
			k1 := b1.String()
			k2 := b2.String()
			entry := initEntry{word: word, weight: weight, fullKey: fullKey}
			d.initExtra[k1] = append(d.initExtra[k1], entry)
			if k2 != k1 {
				d.initExtra[k2] = append(d.initExtra[k2], entry)
			}
		}

		if utf8.RuneCountInString(word) == 1 {
			if _, exists := d.charToPinyinExtra[word]; !exists {
				d.charToPinyinExtra[word] = syls[0]
			}
		}
	}
}

func (d *Dictionary) loadEnglishExtra(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		word, weight, ok := parseEnglishLine(sc.Text())
		if !ok {
			continue
		}
		d.englishExtra = append(d.englishExtra, wordEntry{word: word, weight: weight})
	}
}

// ---------- 只读 mmap + 个人扩充 overlay 统一访问器 ----------

func (d *Dictionary) lookupWordToWubiLocked(word string) (string, bool) {
	best, ok := d.wordToWubiExtra[word]
	if d.base != nil {
		if b, bok := d.base.lookupWordToWubi(word); bok {
			if !ok || len(b) < len(best) {
				return b, true
			}
		}
	}
	return best, ok
}

func (d *Dictionary) lookupCharToPinyinLocked(ch string) (string, bool) {
	if d.base != nil {
		if py, ok := d.base.lookupCharToPinyin(ch); ok {
			return py, true
		}
	}
	py, ok := d.charToPinyinExtra[ch]
	return py, ok
}

func (d *Dictionary) forEachWubiLocked(code string, fn func(word string, weight int) bool) {
	extra := d.wubiExtra[code]
	if len(extra) == 0 {
		if d.base != nil {
			d.base.forEachWubi(code, fn)
		}
		return
	}
	if d.base == nil {
		for _, e := range extra {
			if !fn(e.word, e.weight) {
				return
			}
		}
		return
	}
	var merged []wordEntry
	d.base.forEachWubi(code, func(word string, weight int) bool {
		merged = append(merged, wordEntry{word: word, weight: weight})
		return true
	})
	if len(merged) == 0 {
		for _, e := range extra {
			if !fn(e.word, e.weight) {
				return
			}
		}
		return
	}
	merged = append(merged, extra...)
	for _, e := range dedupSortWordSlice(merged) {
		if !fn(e.word, e.weight) {
			return
		}
	}
}

func (d *Dictionary) forEachWubiPrefixLocked(prefix string, fn func(k string) bool) {
	if d.base != nil && d.base.wubiKeyCount > 0 {
		idx := d.base.lowerBoundKey(d.base.wubiKeyCount, d.base.wubiKeyOff, prefix)
		for i := idx; i < int(d.base.wubiKeyCount); i++ {
			sOff, sLen := d.base.keyAt(d.base.wubiKeyOff, i)
			if !d.base.poolHasPrefix(sOff, sLen, prefix) {
				break
			}
			k := d.base.poolString(sOff, sLen)
			if !fn(k) {
				return
			}
		}
	}
	if len(d.wubiExtraKeys) > 0 {
		idx := sort.SearchStrings(d.wubiExtraKeys, prefix)
		for i := idx; i < len(d.wubiExtraKeys); i++ {
			k := d.wubiExtraKeys[i]
			if !strings.HasPrefix(k, prefix) {
				break
			}
			if d.base != nil {
				if _, _, ok := d.base.findKeyBucket(d.base.wubiKeyCount, d.base.wubiKeyOff, k); ok {
					continue
				}
			}
			if !fn(k) {
				return
			}
		}
	}
}

func (d *Dictionary) forEachWubiAllKeysLocked(fn func(k string) bool) {
	if d.base != nil {
		for i := 0; i < int(d.base.wubiKeyCount); i++ {
			sOff, sLen := d.base.keyAt(d.base.wubiKeyOff, i)
			if !fn(d.base.poolString(sOff, sLen)) {
				return
			}
		}
	}
	for _, k := range d.wubiExtraKeys {
		if d.base != nil {
			if _, _, ok := d.base.findKeyBucket(d.base.wubiKeyCount, d.base.wubiKeyOff, k); ok {
				continue
			}
		}
		if !fn(k) {
			return
		}
	}
}

func (d *Dictionary) forEachPinyinLocked(key string, maxScan int, fn func(word string, weight int) bool) {
	extra := d.pinyinExtra[key]
	if len(extra) == 0 {
		if d.base != nil {
			d.base.forEachPinyin(key, maxScan, fn)
		}
		return
	}
	if d.base == nil {
		limit := len(extra)
		if maxScan > 0 && limit > maxScan {
			limit = maxScan
		}
		for _, e := range extra[:limit] {
			if !fn(e.word, e.weight) {
				return
			}
		}
		return
	}
	var merged []wordEntry
	d.base.forEachPinyin(key, 0, func(word string, weight int) bool {
		merged = append(merged, wordEntry{word: word, weight: weight})
		return true
	})
	if len(merged) == 0 {
		limit := len(extra)
		if maxScan > 0 && limit > maxScan {
			limit = maxScan
		}
		for _, e := range extra[:limit] {
			if !fn(e.word, e.weight) {
				return
			}
		}
		return
	}
	merged = append(merged, extra...)
	sorted := dedupSortWordSlice(merged)
	if maxScan > 0 && len(sorted) > maxScan {
		sorted = sorted[:maxScan]
	}
	for _, e := range sorted {
		if !fn(e.word, e.weight) {
			return
		}
	}
}

func (d *Dictionary) forEachPinyinPrefixLocked(prefix string, fn func(k string) bool) {
	if d.base != nil && d.base.pyKeyCount > 0 {
		idx := d.base.lowerBoundKey(d.base.pyKeyCount, d.base.pyKeyOff, prefix)
		for i := idx; i < int(d.base.pyKeyCount); i++ {
			sOff, sLen := d.base.keyAt(d.base.pyKeyOff, i)
			if !d.base.poolHasPrefix(sOff, sLen, prefix) {
				break
			}
			if !fn(d.base.poolString(sOff, sLen)) {
				return
			}
		}
	}
	if len(d.pinyinExtraKeys) > 0 {
		idx := sort.SearchStrings(d.pinyinExtraKeys, prefix)
		for i := idx; i < len(d.pinyinExtraKeys); i++ {
			k := d.pinyinExtraKeys[i]
			if !strings.HasPrefix(k, prefix) {
				break
			}
			if d.base != nil {
				if _, _, ok := d.base.findKeyBucket(d.base.pyKeyCount, d.base.pyKeyOff, k); ok {
					continue
				}
			}
			if !fn(k) {
				return
			}
		}
	}
}

func (d *Dictionary) forEachInitialsLocked(key string, maxScan int, fn func(word string, weight int, fullKey string) bool) {
	extra := d.initExtra[key]
	if len(extra) == 0 {
		if d.base != nil {
			d.base.forEachInitials(key, maxScan, fn)
		}
		return
	}
	if d.base == nil {
		limit := len(extra)
		if maxScan > 0 && limit > maxScan {
			limit = maxScan
		}
		for _, e := range extra[:limit] {
			if !fn(e.word, e.weight, e.fullKey) {
				return
			}
		}
		return
	}
	var merged []initEntry
	d.base.forEachInitials(key, maxDesktopInitialsEntries, func(word string, weight int, fullKey string) bool {
		merged = append(merged, initEntry{word: word, weight: weight, fullKey: fullKey})
		return true
	})
	if len(merged) == 0 {
		limit := len(extra)
		if maxScan > 0 && limit > maxScan {
			limit = maxScan
		}
		for _, e := range extra[:limit] {
			if !fn(e.word, e.weight, e.fullKey) {
				return
			}
		}
		return
	}
	merged = append(merged, extra...)
	limit := maxScan
	if limit <= 0 || limit > maxDesktopInitialsEntries {
		limit = maxDesktopInitialsEntries
	}
	for _, e := range dedupSortInitSlice(merged, limit) {
		if !fn(e.word, e.weight, e.fullKey) {
			return
		}
	}
}

func (d *Dictionary) forEachEnglishPrefixLocked(low string, fn func(word string, weight int) bool) {
	if d.base != nil {
		d.base.forEachEnglishPrefix(low, fn)
	}
	if len(d.englishExtra) > 0 {
		lo := sort.Search(len(d.englishExtra), func(i int) bool {
			return strings.ToLower(d.englishExtra[i].word) >= low
		})
		for i := lo; i < len(d.englishExtra); i++ {
			e := d.englishExtra[i]
			if !strings.HasPrefix(strings.ToLower(e.word), low) {
				break
			}
			if !fn(e.word, e.weight) {
				return
			}
		}
	}
}

func (d *Dictionary) loadUserDict() {
	raw, err := os.ReadFile(d.userDictPath)
	if err != nil {
		return
	}
	var parsed map[string]map[string]map[string]int
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return
	}
	for _, sec := range []string{"wubi", "pinyin", "english", "phrase", "command", "bigram"} {
		if parsed[sec] != nil {
			d.userFreq[sec] = parsed[sec]
		}
	}
}

func (d *Dictionary) scheduleSaveUserDictLocked() {
	d.saveDirty = true
	if d.saveTimer != nil {
		d.saveTimer.Reset(1200 * time.Millisecond)
		return
	}
	d.saveTimer = time.AfterFunc(1200*time.Millisecond, func() {
		d.FlushUserDict()
	})
}

// FlushUserDict 立即将脏数据写入 data/user_dict.json（退出程序前调用）。
func (d *Dictionary) FlushUserDict() {
	d.mu.Lock()
	if !d.saveDirty {
		d.mu.Unlock()
		return
	}
	d.saveDirty = false
	if d.saveTimer != nil {
		d.saveTimer.Stop()
		d.saveTimer = nil
	}
	raw, err := json.MarshalIndent(d.userFreq, "", "  ")
	path := d.userDictPath
	dataDir := d.userDataDir
	d.mu.Unlock()

	if err != nil {
		return
	}
	_ = os.MkdirAll(dataDir, 0o755)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, path)
	}
}

const (
	defaultBoostDelta = 1200
	maxUserFreqBonus  = 15000

	// pinyinBaseBonus 拼音词条统一基准加分（与 QueryWubi 的 +1000 对齐），
	// 仅用于跨输入法（五笔/拼音）同码竞争，不区分精确与模糊匹配。
	pinyinBaseBonus = 800.0
)

// BoostWord 动态提升选词权重（异步防抖落盘，不阻塞键盘钩子）。
func (d *Dictionary) BoostWord(source, code, word string) {
	d.BoostWordBy(source, code, word, defaultBoostDelta)
}

// SelectionBoostDelta 返回选用第 absIndex 位（0-based）候选时应调整的词频分值：
// 首页首位轻微巩固 (+600)，首页非首位快速提前 (+1500)，第 2 页及以上强力提前 (+2500)。
func SelectionBoostDelta(absIndex, pageSize int) int {
	if pageSize <= 0 {
		pageSize = 5
	}
	delta := 600
	if absIndex >= pageSize {
		delta = 2500
	} else if absIndex > 0 {
		delta = 1500
	}
	return delta
}

// BoostSelection 根据候选所在位置智能提升词频权重。
func (d *Dictionary) BoostSelection(source, code, word string, absIndex, pageSize int) {
	d.BoostWordBy(source, code, word, SelectionBoostDelta(absIndex, pageSize))
}

// BoostWordBy 按指定增量调整词频权重，并异步防抖落盘：
// 正数提升（上限 maxUserFreqBonus，防止旧词锁定无法反超）；
// 负数回退用户跳过的候选此前累计的加分（最低降到 0）。
func (d *Dictionary) BoostWordBy(source, code, word string, delta int) {
	if delta == 0 {
		delta = defaultBoostDelta
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	sec, ok := d.userFreq[source]
	if !ok {
		return
	}
	ck := strings.ToLower(strings.TrimSpace(code))
	if ck == "" || word == "" {
		return
	}
	if sec[ck] == nil {
		sec[ck] = make(map[string]int)
	}
	prev := sec[ck][word]
	next := prev + delta
	if next > maxUserFreqBonus {
		next = maxUserFreqBonus
	}
	if next < 0 {
		next = 0
	}
	if next == prev {
		return
	}
	sec[ck][word] = next
	d.appendSyncOpLocked(DeltaOp{
		Kind:   "freq",
		Source: source,
		Code:   ck,
		Word:   word,
		Bonus:  next,
	})
	d.scheduleSaveUserDictLocked()
}

// GetUserBonus 返回指定词条当前累计的用户词频加分。
func (d *Dictionary) GetUserBonus(source, code, word string) int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	sec := d.userFreq[source]
	if sec == nil {
		return 0
	}
	return sec[strings.ToLower(strings.TrimSpace(code))][word]
}

// AddUserWord 用户手动造词或整句自动学习，立即生效并异步落盘。
func (d *Dictionary) AddUserWord(source, code, word string, weight int) {
	codeLow := strings.ToLower(strings.TrimSpace(code))
	word = strings.TrimSpace(word)
	if codeLow == "" || word == "" {
		return
	}
	if weight <= 0 {
		weight = 2000
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch source {
	case "wubi":
		exists := false
		for i, e := range d.wubiExtra[codeLow] {
			if e.word == word {
				if weight > e.weight {
					d.wubiExtra[codeLow][i].weight = weight
				}
				exists = true
				break
			}
		}
		if !exists {
			d.wubiExtra[codeLow] = append([]wordEntry{{word: word, weight: weight}}, d.wubiExtra[codeLow]...)
		}
		d.wubiExtra[codeLow] = dedupSortWordSlice(d.wubiExtra[codeLow])
		d.wordToWubiExtra[word] = codeLow
		idx := sort.SearchStrings(d.wubiExtraKeys, codeLow)
		if idx >= len(d.wubiExtraKeys) || d.wubiExtraKeys[idx] != codeLow {
			d.wubiExtraKeys = append(d.wubiExtraKeys, "")
			copy(d.wubiExtraKeys[idx+1:], d.wubiExtraKeys[idx:])
			d.wubiExtraKeys[idx] = codeLow
		}
	case "pinyin":
		fullKey := strings.ReplaceAll(strings.ReplaceAll(codeLow, " ", ""), "'", "")
		exists := false
		for i, e := range d.pinyinExtra[fullKey] {
			if e.word == word {
				if weight > e.weight {
					d.pinyinExtra[fullKey][i].weight = weight
				}
				exists = true
				break
			}
		}
		if !exists {
			d.pinyinExtra[fullKey] = append([]wordEntry{{word: word, weight: weight}}, d.pinyinExtra[fullKey]...)
		}
		d.pinyinExtra[fullKey] = dedupSortWordSlice(d.pinyinExtra[fullKey])
		idx := sort.SearchStrings(d.pinyinExtraKeys, fullKey)
		if idx >= len(d.pinyinExtraKeys) || d.pinyinExtraKeys[idx] != fullKey {
			d.pinyinExtraKeys = append(d.pinyinExtraKeys, "")
			copy(d.pinyinExtraKeys[idx+1:], d.pinyinExtraKeys[idx:])
			d.pinyinExtraKeys[idx] = fullKey
		}
		codeLow = fullKey
	}
	if sec, ok := d.userFreq[source]; ok {
		if sec[codeLow] == nil {
			sec[codeLow] = make(map[string]int)
		}
		next := sec[codeLow][word] + defaultBoostDelta
		if next > maxUserFreqBonus {
			next = maxUserFreqBonus
		}
		sec[codeLow][word] = next
		d.scheduleSaveUserDictLocked()
	}
}

func (d *Dictionary) getWubiHintLocked(text string) string {
	if code, ok := d.lookupWordToWubiLocked(text); ok {
		return "五:" + code
	}
	runes := []rune(text)
	if len(runes) >= 2 && len(runes) <= 4 {
		codes := make([]string, len(runes))
		for i, r := range runes {
			c, ok := d.lookupWordToWubiLocked(string(r))
			if !ok || c == "" {
				return ""
			}
			codes[i] = c
		}
		take := func(s string, n int) string {
			if len(s) < n {
				return s
			}
			return s[:n]
		}
		switch len(runes) {
		case 2:
			return "五:" + take(codes[0], 2) + take(codes[1], 2)
		case 3:
			return "五:" + take(codes[0], 1) + take(codes[1], 1) + take(codes[2], 2)
		default:
			return "五:" + take(codes[0], 1) + take(codes[1], 1) + take(codes[2], 1) + take(codes[len(codes)-1], 1)
		}
	}
	return ""
}

func (d *Dictionary) getPinyinHintLocked(text string) string {
	runes := []rune(text)
	if len(runes) == 1 {
		if py, ok := d.lookupCharToPinyinLocked(text); ok {
			return "拼:" + py
		}
		return ""
	}
	if len(runes) >= 2 && len(runes) <= 4 {
		pys := make([]string, len(runes))
		for i, r := range runes {
			py, ok := d.lookupCharToPinyinLocked(string(r))
			if !ok || py == "" {
				return ""
			}
			pys[i] = py
		}
		return "拼:" + strings.Join(pys, "'")
	}
	return ""
}

// QueryWubi 查询五笔86候选词（支持 O(log N) 有序前缀补全与 z 键万能学习通配符）。
func (d *Dictionary) QueryWubi(code string, showHint bool, limit int) []Candidate {
	code = strings.ToLower(code)
	if code == "" || len(code) > 4 {
		return nil
	}
	if limit <= 0 {
		limit = 30
	}

	d.mu.RLock()
	defer d.mu.RUnlock()

	res := make(map[string]Candidate)
	userBucket := d.userFreq["wubi"][code]

	if !strings.Contains(code, "z") {
		d.forEachWubiLocked(code, func(word string, weight int) bool {
			score := float64(weight+userBucket[word]) + 1000.0
			hint := ""
			if showHint {
				hint = d.getPinyinHintLocked(word)
			}
			if prev, ok := res[word]; !ok || score > prev.Score {
				res[word] = Candidate{Text: word, Code: code, Source: "wubi", Score: score, Hint: hint}
			}
			return true
		})
		for word, bonus := range userBucket {
			if _, ok := res[word]; !ok {
				hint := ""
				if showHint {
					hint = d.getPinyinHintLocked(word)
				}
				res[word] = Candidate{Text: word, Code: code, Source: "wubi", Score: 1500.0 + float64(bonus), Hint: hint}
			}
		}
		if len(res) < 5 && (len(code) == 2 || len(code) == 3) {
			d.forEachWubiPrefixLocked(code, func(k string) bool {
				if len(res) >= limit {
					return false
				}
				if k == code {
					return true
				}
				kBucket := d.userFreq["wubi"][k]
				added := 0
				d.forEachWubiLocked(k, func(word string, weight int) bool {
					if added >= 3 {
						return false
					}
					added++
					if _, ok := res[word]; !ok {
						bonus := kBucket[word]
						if k != code {
							bonus += userBucket[word]
						}
						res[word] = Candidate{
							Text:   word,
							Code:   k,
							Source: "wubi",
							Score:  float64(weight)*0.35 + float64(bonus),
							Hint:   "~" + k[len(code):],
						}
					}
					return true
				})
				return true
			})
		}
	} else {
		d.forEachWubiAllKeysLocked(func(k string) bool {
			if len(k) != len(code) {
				return true
			}
			matched := true
			for i := 0; i < len(code); i++ {
				if code[i] != 'z' && code[i] != k[i] {
					matched = false
					break
				}
			}
			if !matched {
				return true
			}
			kBucket := d.userFreq["wubi"][k]
			added := 0
			d.forEachWubiLocked(k, func(word string, weight int) bool {
				if added >= 3 {
					return false
				}
				added++
				if _, ok := res[word]; !ok {
					bonus := kBucket[word]
					res[word] = Candidate{
						Text:   word,
						Code:   k,
						Source: "wubi",
						Score:  float64(weight)*0.8 + float64(bonus),
						Hint:   "五:" + k,
					}
				}
				return true
			})
			return len(res) < limit
		})
	}

	out := make([]Candidate, 0, len(res))
	for _, c := range res {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Text < out[j].Text
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// IsValidBigramWord 判断词条是否可作为词对搭配（1~4 个汉字）。
func IsValidBigramWord(word string) bool {
	w := strings.TrimSpace(word)
	cnt := utf8.RuneCountInString(w)
	if cnt < 1 || cnt > 4 {
		return false
	}
	for _, r := range w {
		if !unicode.Is(unicode.Han, r) {
			return false
		}
	}
	return true
}

func isValidBigramPair(prevWord, nextWord string) bool {
	pw := strings.TrimSpace(prevWord)
	nw := strings.TrimSpace(nextWord)
	if !IsValidBigramWord(pw) || !IsValidBigramWord(nw) {
		return false
	}
	return utf8.RuneCountInString(pw)+utf8.RuneCountInString(nw) >= 3
}

// RecordBigram 记录一条「前词 -> 后词」个人词对搭配偏好，自动持久化并纳入局域网增量同步。
func (d *Dictionary) RecordBigram(prevWord, nextWord string) {
	if !isValidBigramPair(prevWord, nextWord) {
		return
	}
	d.BoostWordBy("bigram", strings.TrimSpace(prevWord), strings.TrimSpace(nextWord), 1800)
}

// RecordBigrams 依次记录分段词串中每一对相邻词的搭配关联。
func (d *Dictionary) RecordBigrams(segments []string) {
	for i := 0; i+1 < len(segments); i++ {
		d.RecordBigram(segments[i], segments[i+1])
	}
}

func (d *Dictionary) bigramBonusLocked(prevWord, nextWord string) float64 {
	if prevWord == "" || nextWord == "" {
		return 0
	}
	sec := d.userFreq["bigram"]
	if sec == nil {
		return 0
	}
	b := sec[prevWord][nextWord]
	if b <= 0 {
		return 0
	}
	return 2200.0 + float64(b)*0.65
}

func (d *Dictionary) maxPrevBigramBonusLocked(prevWords map[string]bool, nextWord string) float64 {
	best := 0.0
	for pw := range prevWords {
		if b := d.bigramBonusLocked(pw, nextWord); b > best {
			best = b
		}
	}
	return best
}

func (d *Dictionary) wordToInitialsLocked(word string) string {
	runes := []rune(strings.TrimSpace(word))
	if len(runes) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, r := range runes {
		pyRaw, _ := d.lookupCharToPinyinLocked(string(r))
		py := strings.ToLower(strings.TrimSpace(pyRaw))
		if py == "" || py[0] < 'a' || py[0] > 'z' {
			return ""
		}
		sb.WriteByte(py[0])
	}
	return sb.String()
}

type wordScore struct {
	word  string
	score float64
}

type composedSentence struct {
	text      string
	segments  []string
	score     float64
	complete  bool
	hasBigram bool
}

func isInitialToken(s string) bool {
	return s == "zh" || s == "ch" || s == "sh" || (len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' && !strings.ContainsRune("aeiouv", rune(s[0])))
}

func isCompleteSyllable(s string) bool {
	return fuzzy.ValidSyllables[s] || (strings.HasSuffix(s, "on") && fuzzy.ValidSyllables[s+"g"])
}

func allCompleteSyllables(syls []string) bool {
	for _, s := range syls {
		if !isCompleteSyllable(s) {
			return false
		}
	}
	return len(syls) > 0
}

// topTrailingPrefixesLocked 对连打尚未输完的尾部音节前缀（如 panzhongj / panzhongjiank）
// 通过精确音节前缀枚举返回 Top-K 联想候选，确保在已学搭配加分时不被字母序靠前的其它高频词截断。
func (d *Dictionary) topTrailingPrefixesLocked(subSyls []string, prevWords map[string]bool, fuzzyEnabled bool, fuzzyRules map[string]bool, maxK int) []wordScore {
	if len(subSyls) == 0 || maxK <= 0 {
		return nil
	}

	bestByWord := make(map[string]float64)
	addCandidate := func(w string, sc float64) {
		if prev, ok := bestByWord[w]; !ok || sc > prev {
			bestByWord[w] = sc
		}
	}

	hasBigramTarget := func(w string) bool {
		return d.maxPrevBigramBonusLocked(prevWords, w) > 0
	}

	// 1. 全声母简拼尾部（如 ["j", "k"] -> jiankong 监控）
	if len(subSyls) >= 2 {
		allInit := true
		for _, s := range subSyls {
			if !isInitialToken(s) {
				allInit = false
				break
			}
		}
		if allInit {
			initKey := strings.Join(subSyls, "")
			for _, iv := range fuzzy.ExpandInitials(initKey, fuzzyEnabled, fuzzyRules, 4) {
				jpBucket := d.userFreq["pinyin"][iv.FullKey]
				idx := 0
				d.forEachInitialsLocked(iv.FullKey, 24, func(word string, weight int, _ string) bool {
					curIdx := idx
					idx++
					if curIdx >= 12 && !hasBigramTarget(word) {
						return true
					}
					if utf8.RuneCountInString(word) != len(subSyls) {
						return true
					}
					sc := (float64(weight) + float64(jpBucket[word])) * iv.Weight * 0.80
					addCandidate(word, sc)
					return true
				})
			}
			if len(bestByWord) > 0 {
				return sortAndTakeTopWordScores(bestByWord, prevWords, d, maxK)
			}
		}
	}

	// 2. 多音节词且末音节未输完（如 ["jian", "k"] / ["jian", "ko"]）：
	// 改用 SyllablesByPrefix 精确枚举合法末音节并直接查 map，避免前缀扫描被 jiankang* 长词截断漏掉 jiankong。
	if len(subSyls) == 2 && fuzzy.ValidSyllables[subSyls[0]] {
		type prefVar struct {
			key    string
			weight float64
		}
		last := subSyls[1]
		lead := subSyls[0]
		s2List := fuzzy.SyllablesByPrefix[last]
		if len(s2List) == 0 {
			return nil
		}
		pvs := []prefVar{{key: lead, weight: 1.0}}
		if fuzzyEnabled {
			for _, qv := range fuzzy.ExpandQuery(lead, true, fuzzyRules, 4) {
				if qv.FullKey == lead {
					continue
				}
				pvs = append(pvs, prefVar{key: qv.FullKey, weight: qv.Weight})
			}
		}
		for _, pv := range pvs {
			for _, s2 := range s2List {
				fullK := pv.key + s2
				uBucket := d.userFreq["pinyin"][fullK]
				scale := 0.85
				if pv.weight < 0.99 {
					scale = 0.75
				}
				idx := 0
				d.forEachPinyinLocked(fullK, 24, func(word string, weight int) bool {
					curIdx := idx
					idx++
					if curIdx >= 3 && !hasBigramTarget(word) {
						return true
					}
					if utf8.RuneCountInString(word) != 2 {
						return true
					}
					sc := (float64(weight) + float64(uBucket[word])) * pv.weight * scale
					addCandidate(word, sc)
					return true
				})
			}
		}
		return sortAndTakeTopWordScores(bestByWord, prevWords, d, maxK)
	}

	// 3. 单音节尾部前缀（如 "j" / "zh" / "ko"）
	if len(subSyls) != 1 {
		return nil
	}
	sList := fuzzy.SyllablesByPrefix[subSyls[0]]
	for _, k := range sList {
		uBucket := d.userFreq["pinyin"][k]
		idx := 0
		d.forEachPinyinLocked(k, 16, func(word string, weight int) bool {
			curIdx := idx
			idx++
			if curIdx >= 2 && !hasBigramTarget(word) {
				return true
			}
			if utf8.RuneCountInString(word) != 1 {
				return true
			}
			sc := (float64(weight) + float64(uBucket[word])) * 0.75
			addCandidate(word, sc)
			return true
		})
	}
	return sortAndTakeTopWordScores(bestByWord, prevWords, d, maxK)
}

func sortAndTakeTopWordScores(bestByWord map[string]float64, prevWords map[string]bool, d *Dictionary, maxK int) []wordScore {
	if len(bestByWord) == 0 {
		return nil
	}
	type rankedWord struct {
		ws    wordScore
		total float64
	}
	items := make([]rankedWord, 0, len(bestByWord))
	for w, sc := range bestByWord {
		items = append(items, rankedWord{
			ws:    wordScore{word: w, score: sc},
			total: sc + d.maxPrevBigramBonusLocked(prevWords, w),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].total != items[j].total {
			return items[i].total > items[j].total
		}
		return items[i].ws.word < items[j].ws.word
	})
	if len(items) > maxK {
		items = items[:maxK]
	}
	out := make([]wordScore, len(items))
	for i, it := range items {
		out[i] = it.ws
	}
	return out
}

func (d *Dictionary) composeSentencesLocked(syls []string, fuzzyEnabled bool, fuzzyRules map[string]bool, maxResults int) []composedSentence {
	n := len(syls)
	if n < 2 || n > 16 || maxResults <= 0 {
		return nil
	}

	const beamK = 5
	type dpNode struct {
		text       string
		lastWord   string
		segments   []string
		score      float64
		usedPrefix bool
		hasBigram  bool
	}

	dp := make([][]dpNode, n+1)
	dp[0] = []dpNode{{}}

	pushNode := func(pos int, cand dpNode) {
		list := dp[pos]
		for idx, existing := range list {
			if existing.text == cand.text {
				if cand.score > existing.score || (!cand.usedPrefix && existing.usedPrefix && cand.score >= existing.score-50) {
					list[idx] = cand
				}
				return
			}
		}
		dp[pos] = append(list, cand)
	}

	pruneBeam := func(pos int, k int) {
		list := dp[pos]
		if len(list) <= 1 {
			return
		}
		sort.Slice(list, func(a, b int) bool {
			if list[a].score != list[b].score {
				return list[a].score > list[b].score
			}
			return list[a].text < list[b].text
		})
		if len(list) > k {
			list = list[:k]
		}
		dp[pos] = list
	}

	for i := 0; i < n; i++ {
		if len(dp[i]) == 0 {
			continue
		}
		pruneBeam(i, beamK)

		prevWords := make(map[string]bool, len(dp[i]))
		for _, prev := range dp[i] {
			if prev.lastWord != "" {
				prevWords[prev.lastWord] = true
			}
		}

		maxSpan := n - i
		if maxSpan > 4 {
			maxSpan = 4
		}
		for span := maxSpan; span >= 1; span-- {
			subSyls := syls[i : i+span]
			spanBonus := 0.0
			if span == 2 {
				spanBonus = 4800.0
			} else if span == 3 {
				spanBonus = 9500.0
			} else if span >= 4 {
				spanBonus = 14500.0
			}

			exactByWord := make(map[string]float64)
			if allCompleteSyllables(subSyls) {
				var subVars []fuzzy.QueryVariant
				if span == 1 {
					subVars = fuzzy.ExpandSyllable(subSyls[0], fuzzyEnabled, fuzzyRules)
				} else {
					subVars = fuzzy.ExpandQuery(strings.Join(subSyls, "'"), fuzzyEnabled, fuzzyRules, 8)
				}
				for _, sv := range subVars {
					userBucket := d.userFreq["pinyin"][sv.FullKey]
					picked := 0
					d.forEachPinyinLocked(sv.FullKey, 24, func(word string, weight int) bool {
						if utf8.RuneCountInString(word) != span {
							return true
						}
						isUserHit := userBucket[word] > 0
						isBigramHit := d.maxPrevBigramBonusLocked(prevWords, word) > 0
						if picked >= 4 && !isUserHit && !isBigramHit {
							return true
						}
						if picked < 4 {
							picked++
						}
						// 跨度奖励不参与模糊权重衰减：否则整句 DP 会偏向「全精确低声调字拼凑」，
						// 而不是「我是 / 南方」这类高频模糊词，导致 wosilanfangren 拼不出「我是南方人」。
						sc := float64(weight+userBucket[word])*sv.Weight + spanBonus
						if prev, ok := exactByWord[word]; !ok || sc > prev {
							exactByWord[word] = sc
						}
						return true
					})
				}
			}

			var spanCands []wordScore
			usedPrefix := false
			if len(exactByWord) > 0 {
				spanCands = sortAndTakeTopWordScores(exactByWord, prevWords, d, 4)
			} else if i > 0 && i+span == n && span <= 2 {
				prefSpanBonus := spanBonus
				if span >= 2 {
					prefSpanBonus = spanBonus * 0.72
				}
				for _, pw := range d.topTrailingPrefixesLocked(syls[i:i+span], prevWords, fuzzyEnabled, fuzzyRules, 5) {
					spanCands = append(spanCands, wordScore{
						word:  pw.word,
						score: pw.score + prefSpanBonus,
					})
				}
				usedPrefix = len(spanCands) > 0
			}

			for _, prev := range dp[i] {
				for _, w := range spanCands {
					bBonus := d.bigramBonusLocked(prev.lastWord, w.word)
					nextSegs := make([]string, len(prev.segments)+1)
					copy(nextSegs, prev.segments)
					nextSegs[len(prev.segments)] = w.word
					pushNode(i+span, dpNode{
						text:       prev.text + w.word,
						lastWord:   w.word,
						segments:   nextSegs,
						score:      prev.score + w.score + bBonus,
						usedPrefix: prev.usedPrefix || usedPrefix,
						hasBigram:  prev.hasBigram || bBonus > 0,
					})
				}
			}
		}

		// 已学词对前缀直达捷径：当用户已形成「盘中 -> 监控」搭配偏好时，
		// 即便后续只输入 panzhongj / panzhongjian / panzhongjk，也可直达「盘中监控」。
		if i > 0 && n-i <= 2 {
			trailingRaw := strings.Join(syls[i:n], "")
			if trailingRaw != "" {
				bigramSec := d.userFreq["bigram"]
				for _, prev := range dp[i] {
					if prev.lastWord == "" || bigramSec == nil {
						continue
					}
					for nextWord, bVal := range bigramSec[prev.lastWord] {
						if bVal <= 0 {
							continue
						}
						nextPy := d.wordToFullPinyinLocked(nextWord)
						nextInit := d.wordToInitialsLocked(nextWord)
						matchFullPref := nextPy != "" && strings.HasPrefix(nextPy, trailingRaw) && nextPy != trailingRaw
						matchInitPref := len(trailingRaw) >= 2 && nextInit != "" && strings.HasPrefix(nextInit, trailingRaw)
						if !matchFullPref && !matchInitPref {
							continue
						}
						bBonus := d.bigramBonusLocked(prev.lastWord, nextWord)
						nextSegs := make([]string, len(prev.segments)+1)
						copy(nextSegs, prev.segments)
						nextSegs[len(prev.segments)] = nextWord
						pushNode(n, dpNode{
							text:       prev.text + nextWord,
							lastWord:   nextWord,
							segments:   nextSegs,
							score:      prev.score + 2600.0 + bBonus + 4800.0*0.72,
							usedPrefix: true,
							hasBigram:  true,
						})
					}
				}
			}
		}
	}

	buildResult := func(nodes []dpNode, scale float64, allowComplete bool) []composedSentence {
		if len(nodes) == 0 {
			return nil
		}
		sort.Slice(nodes, func(a, b int) bool {
			if nodes[a].score != nodes[b].score {
				return nodes[a].score > nodes[b].score
			}
			return nodes[a].text < nodes[b].text
		})
		if len(nodes) > maxResults {
			nodes = nodes[:maxResults]
		}
		out := make([]composedSentence, 0, len(nodes))
		for _, nd := range nodes {
			if nd.text == "" {
				continue
			}
			out = append(out, composedSentence{
				text:      nd.text,
				segments:  nd.segments,
				score:     nd.score * scale,
				complete:  allowComplete && !nd.usedPrefix,
				hasBigram: nd.hasBigram,
			})
		}
		return out
	}

	if len(dp[n]) > 0 {
		return buildResult(dp[n], 1.0, true)
	}
	for reach := n - 1; reach >= 1; reach-- {
		if len(dp[reach]) > 0 {
			return buildResult(dp[reach], 0.7, false)
		}
	}
	return nil
}

// QueryPinyin 查询拼音候选词（支持全拼、简拼、12 组模糊音、O(log N) 前缀联想与动态规划整句组词）。
func (d *Dictionary) QueryPinyin(rawCode string, fuzzyEnabled bool, fuzzyRules map[string]bool, showHint bool, limit int) []Candidate {
	code := strings.TrimSpace(strings.ToLower(rawCode))
	if code == "" {
		return nil
	}
	if limit <= 0 {
		limit = 40
	}

	variants := fuzzy.ExpandQuery(code, fuzzyEnabled, fuzzyRules, 48)
	paths := fuzzy.SegmentPinyin(code, 2)

	d.mu.RLock()
	defer d.mu.RUnlock()

	res := make(map[string]Candidate)

	for _, v := range variants {
		userBucket := d.userFreq["pinyin"][v.FullKey]
		isFuzzy := v.Weight < 0.99
		d.forEachPinyinLocked(v.FullKey, 0, func(word string, weight int) bool {
			bonus := userBucket[word]
			runeLen := len([]rune(word))
			lenBonus := 0.0
			if runeLen >= 2 {
				lenBonus = 250.0 * float64(runeLen-1)
			}
			// pinyinBaseBonus 与五笔 QueryWubi 的 +1000 基准对齐，保证混输模式下拼音候选可与五笔竞争；
			// 关键点：该基准对精确与模糊变体一视同仁（不额外给精确匹配加分），
			// 否则生僻精确字会全面压制高频模糊词（如 si 打不出「是」）。
			score := (float64(weight)+float64(bonus)+lenBonus)*v.Weight + pinyinBaseBonus
			if prev, ok := res[word]; !ok || score > prev.Score {
				hint := ""
				if showHint {
					hint = d.getWubiHintLocked(word)
				}
				if isFuzzy && hint != "" {
					hint = "模糊|" + hint
				} else if isFuzzy {
					hint = "模糊:" + v.FullKey
				}
				res[word] = Candidate{
					Text:   word,
					Code:   v.FullKey,
					Source: "pinyin",
					Score:  score,
					Hint:   hint,
				}
			}
			return true
		})

		for word, bonus := range userBucket {
			score := (1200.0 + float64(bonus)) * v.Weight
			if prev, ok := res[word]; !ok || score > prev.Score {
				hint := ""
				if showHint {
					hint = d.getWubiHintLocked(word)
				}
				res[word] = Candidate{Text: word, Code: v.FullKey, Source: "pinyin", Score: score, Hint: hint}
			}
		}
	}

	cleanKey := strings.ReplaceAll(code, "'", "")
	for word, bonus := range d.userFreq["pinyin"][cleanKey] {
		score := 1200.0 + float64(bonus)
		if prev, ok := res[word]; !ok || score > prev.Score {
			hint := ""
			if showHint {
				hint = d.getWubiHintLocked(word)
			}
			res[word] = Candidate{Text: word, Code: cleanKey, Source: "pinyin", Score: score, Hint: hint}
		}
	}

	if len(paths) > 0 {
		hadExact := len(res) > 0
		mergedMap := make(map[string]composedSentence)
		maxTry := len(paths)
		if maxTry > 2 {
			maxTry = 2
		}
		minPathLen := 0
		for _, p := range paths[:maxTry] {
			if len(p) >= 2 && (minPathLen == 0 || len(p) < minPathLen) {
				minPathLen = len(p)
			}
		}
		for _, p := range paths[:maxTry] {
			if len(p) < 2 {
				continue
			}
			pathPenalty := float64(len(p)-minPathLen) * 3200.0
			for _, cs := range d.composeSentencesLocked(p, fuzzyEnabled, fuzzyRules, 5) {
				if pathPenalty > 0 {
					cs.score -= pathPenalty
				}
				if prev, ok := mergedMap[cs.text]; !ok || (cs.complete && !prev.complete) || (cs.complete == prev.complete && cs.score > prev.score) {
					mergedMap[cs.text] = cs
				}
			}
		}
		if len(mergedMap) > 0 {
			merged := make([]composedSentence, 0, len(mergedMap))
			for _, cs := range mergedMap {
				merged = append(merged, cs)
			}
			sortScore := func(cs composedSentence) float64 {
				s := 1800.0 + cs.score*0.05
				if cs.complete && !cs.hasBigram {
					s += 80.0
				}
				return s
			}
			sort.Slice(merged, func(i, j int) bool {
				si, sj := sortScore(merged[i]), sortScore(merged[j])
				if si != sj {
					return si > sj
				}
				return merged[i].text < merged[j].text
			})

			inserted := 0
			nonBigramAdded := 0
			maxInsert := 5
			if hadExact {
				maxInsert = 3
			}
			for _, cs := range merged {
				if inserted >= maxInsert {
					break
				}
				if hadExact && !cs.hasBigram && nonBigramAdded >= 1 {
					continue
				}
				if _, exists := res[cs.text]; exists {
					continue
				}
				hint := "联想"
				if cs.complete {
					hint = "整句"
				}
				res[cs.text] = Candidate{
					Text:     cs.text,
					Code:     cleanKey,
					Source:   "pinyin",
					Score:    sortScore(cs),
					Hint:     hint,
					Composed: cs.complete,
					Segments: cs.segments,
				}
				inserted++
				if !cs.hasBigram {
					nonBigramAdded++
				}
			}
		}
	}

	if len(cleanKey) >= 2 && len(cleanKey) <= 6 {
		// 简拼同步支持模糊音：l/n、f/h、r/l、k/g 等首字母不同的规则通过 ExpandInitials 展开
		initVars := fuzzy.ExpandInitials(cleanKey, fuzzyEnabled, fuzzyRules, 8)
		for _, iv := range initVars {
			maxAdd := 6
			if iv.Weight >= 0.99 {
				maxAdd = 12
			}
			jpBucket := d.userFreq["pinyin"][iv.FullKey]
			d.forEachInitialsLocked(iv.FullKey, maxAdd, func(word string, weight int, fullKey string) bool {
				bonus := jpBucket[word]
				if fullKey != "" && fullKey != iv.FullKey {
					bonus += d.userFreq["pinyin"][fullKey][word]
				}
				score := (float64(weight)*0.55 + float64(bonus)) * iv.Weight
				if prev, ok := res[word]; !ok || score > prev.Score {
					hint := ""
					if showHint {
						hint = d.getWubiHintLocked(word)
					}
					res[word] = Candidate{Text: word, Code: iv.FullKey, Source: "pinyin", Score: score, Hint: hint}
				}
				return true
			})
		}
	}

	if len(res) < 8 && len(cleanKey) >= 2 {
		d.forEachPinyinPrefixLocked(cleanKey, func(k string) bool {
			if len(res) >= limit {
				return false
			}
			if k == cleanKey {
				return true
			}
			kBucket := d.userFreq["pinyin"][k]
			d.forEachPinyinLocked(k, 3, func(word string, weight int) bool {
				score := float64(weight)*0.32 + float64(kBucket[word])
				if prev, ok := res[word]; !ok || score > prev.Score {
					hint := ""
					if showHint {
						hint = d.getWubiHintLocked(word)
					}
					res[word] = Candidate{Text: word, Code: k, Source: "pinyin", Score: score, Hint: hint}
				}
				return true
			})
			return true
		})
	}

	out := make([]Candidate, 0, len(res))
	for _, c := range res {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Text < out[j].Text
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// QueryEnglish 英文前缀补全。
func (d *Dictionary) QueryEnglish(prefix string, limit int) []Candidate {
	if prefix == "" {
		return nil
	}
	if limit <= 0 {
		limit = 10
	}
	low := strings.ToLower(prefix)

	d.mu.RLock()
	defer d.mu.RUnlock()

	var out []Candidate
	seen := make(map[string]bool)
	allUpper := len(prefix) > 1 && strings.ToUpper(prefix) == prefix
	firstUpper := unicode.IsUpper(rune(prefix[0]))
	userBucket := d.userFreq["english"][low]

	d.forEachEnglishPrefixLocked(low, func(word string, weight int) bool {
		if !seen[word] {
			seen[word] = true
			display := word
			if allUpper {
				display = strings.ToUpper(word)
			} else if firstUpper && len(word) > 0 {
				display = strings.ToUpper(word[:1]) + word[1:]
			}
			bonus := userBucket[word]
			if b := userBucket[display]; b > bonus {
				bonus = b
			}
			score := float64(weight + bonus)
			if strings.ToLower(word) == low {
				score += 500.0
			}
			out = append(out, Candidate{Text: display, Code: low, Source: "english", Score: score, Hint: "En"})
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if len(out[i].Text) != len(out[j].Text) {
			return len(out[i].Text) < len(out[j].Text)
		}
		return out[i].Text < out[j].Text
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ImportFile 导入外部 Rime YAML 或万能五笔/极点五笔 TXT 大词库。
func (d *Dictionary) ImportFile(kind, srcPath string) (int, string, error) {
	if kind != "wubi" && kind != "pinyin" {
		return 0, "", fmt.Errorf("不支持的词库类型: %s（仅支持 wubi / pinyin）", kind)
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()

	inBody := !strings.HasSuffix(strings.ToLower(srcPath), ".yaml") && !strings.HasSuffix(strings.ToLower(srcPath), ".yml")
	var outLines []string

	sc := bufio.NewScanner(f)
	// 支持超长行词库
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if !inBody {
			if line == "..." {
				inBody = true
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if kind == "wubi" {
			var parts []string
			if strings.Contains(line, "\t") {
				parts = strings.Split(line, "\t")
			} else {
				parts = strings.Fields(line)
			}
			if len(parts) < 2 {
				continue
			}
			if isASCIIPinyin(parts[0]) && !strings.Contains(parts[0], " ") {
				code := strings.ToLower(parts[0])
				for idx, word := range parts[1:] {
					if _, err := strconv.Atoi(word); err == nil {
						continue
					}
					w := 500 - idx*30
					if w < 10 {
						w = 10
					}
					outLines = append(outLines, fmt.Sprintf("%s\t%s\t%d\n", code, word, w))
				}
			} else {
				word := strings.TrimSpace(parts[0])
				code := strings.ToLower(strings.TrimSpace(parts[1]))
				if !isASCIIPinyin(code) {
					continue
				}
				w := 200
				if len(parts) >= 3 {
					if parsed, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil {
						w = parsed
					}
				}
				outLines = append(outLines, fmt.Sprintf("%s\t%s\t%d\n", code, word, w))
			}
		} else {
			parts := strings.Split(line, "\t")
			if len(parts) < 2 {
				continue
			}
			word := strings.TrimSpace(parts[0])
			py := strings.ToLower(strings.TrimSpace(parts[1]))
			if word == "" || py == "" {
				continue
			}
			w := 200
			if len(parts) >= 3 {
				if parsed, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil {
					w = parsed
				}
			}
			outLines = append(outLines, fmt.Sprintf("%s\t%s\t%d\n", word, py, w))
		}
	}

	dstName := "wubi86_extra.txt"
	if kind == "pinyin" {
		dstName = "pinyin_extra.txt"
	}
	dstPath := filepath.Join(d.userDataDir, dstName)
	_ = os.MkdirAll(d.userDataDir, 0o755)
	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, "", err
	}
	for _, l := range outLines {
		_, _ = outFile.WriteString(l)
	}
	_ = outFile.Close()
	d.Reload()
	return len(outLines), dstPath, nil
}
