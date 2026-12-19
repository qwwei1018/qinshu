package dict

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"qinshu/internal/fuzzy"
)

// desktop_dict.qdict (QDD1 v1): 桌面端专用只读 mmap 二进制词库缓存。
// 保留五笔86、完整全拼（原始权重不截断）、简拼 Top-24（带 uint32 全拼键索引，零重复 syllables 字符串）、
// 英文词表、wordToWubi 反查表、charToPinyin 反查表，全部平坦无 Go 指针，供操作系统按页只读映射。

const (
	desktopDictMagic          = "QDD1"
	desktopDictVersion        = uint32(1)
	desktopHeaderSize         = 128
	maxDesktopQDictSize       = 512 << 20 // 512 MiB 安全上限
	desktopDictCacheFileName  = "desktop_dict.qdict"
	maxDesktopInitialsEntries = 24
)

type sourceFingerprint struct {
	size  int64
	mtime int64
}

func statFingerprint(path string) sourceFingerprint {
	info, err := os.Stat(path)
	if err != nil {
		return sourceFingerprint{size: -1, mtime: 0}
	}
	return sourceFingerprint{
		size:  info.Size(),
		mtime: info.ModTime().UnixNano(),
	}
}

type desktopDict struct {
	mapped *mappedFile
	data   []byte

	wubiKeyCount uint32
	wubiKeyOff   uint32
	wubiEntryOff uint32
	wubiEntries  int

	pyKeyCount uint32
	pyKeyOff   uint32
	pyEntryOff uint32
	pyEntries  int

	initKeyCount uint32
	initKeyOff   uint32
	initEntryOff uint32

	enCount    uint32
	enEntryOff uint32

	w2wCount uint32
	w2wOff   uint32

	c2pCount uint32
	c2pOff   uint32

	strPoolOff uint32
	strPoolLen uint32
}

func (dd *desktopDict) close() {
	if dd == nil {
		return
	}
	dd.data = nil
	if dd.mapped != nil {
		dd.mapped.Close()
		dd.mapped = nil
	}
}

func openOrBuildDesktopDict(dataDir, cacheDir string) (*desktopDict, error) {
	wubiPath := filepath.Join(dataDir, "wubi86.txt")
	pyPath := filepath.Join(dataDir, "pinyin.txt")
	enPath := filepath.Join(dataDir, "english.txt")
	fps := [3]sourceFingerprint{
		statFingerprint(wubiPath),
		statFingerprint(pyPath),
		statFingerprint(enPath),
	}

	cachePath := filepath.Join(cacheDir, desktopDictCacheFileName)
	if dd, err := openDesktopDict(cachePath, fps); err == nil {
		return dd, nil
	}

	if err := buildDesktopDict(wubiPath, pyPath, enPath, fps, cachePath); err != nil {
		return nil, err
	}
	// 及时归还构建阶段产生的临时解析对象内存，降低常驻 Working Set 峰值
	runtime.GC()
	debug.FreeOSMemory()

	return openDesktopDict(cachePath, fps)
}

func openDesktopDict(path string, expected [3]sourceFingerprint) (*desktopDict, error) {
	mf, err := openMappedFile(path)
	if err != nil {
		return nil, err
	}
	dd, err := parseDesktopDictHeader(mf.data, expected)
	if err != nil {
		mf.Close()
		return nil, err
	}
	dd.mapped = mf
	return dd, nil
}

func parseDesktopDictHeader(data []byte, expected [3]sourceFingerprint) (*desktopDict, error) {
	if len(data) < desktopHeaderSize {
		return nil, fmt.Errorf("cache too small")
	}
	if string(data[0:4]) != desktopDictMagic {
		return nil, fmt.Errorf("bad magic")
	}
	if binary.LittleEndian.Uint32(data[4:8]) != desktopDictVersion {
		return nil, fmt.Errorf("version mismatch")
	}
	for i := 0; i < 3; i++ {
		off := 16 + i*16
		sz := int64(binary.LittleEndian.Uint64(data[off : off+8]))
		mt := int64(binary.LittleEndian.Uint64(data[off+8 : off+16]))
		if sz != expected[i].size || mt != expected[i].mtime {
			return nil, fmt.Errorf("source fingerprint changed")
		}
	}

	u32 := func(off int) uint32 {
		return binary.LittleEndian.Uint32(data[off : off+4])
	}
	dd := &desktopDict{
		data:         data,
		wubiKeyCount: u32(64),
		wubiKeyOff:   u32(68),
		wubiEntryOff: u32(72),
		pyKeyCount:   u32(76),
		pyKeyOff:     u32(80),
		pyEntryOff:   u32(84),
		initKeyCount: u32(88),
		initKeyOff:   u32(92),
		initEntryOff: u32(96),
		enCount:      u32(100),
		enEntryOff:   u32(104),
		w2wCount:     u32(108),
		w2wOff:       u32(112),
		c2pCount:     u32(116),
		c2pOff:       u32(120),
		strPoolOff:   u32(124),
	}

	total := uint64(len(data))
	if uint64(dd.strPoolOff) > total {
		return nil, fmt.Errorf("invalid string pool offset")
	}
	dd.strPoolLen = uint32(total - uint64(dd.strPoolOff))

	// 严格校验各段边界，防止损坏缓存触发越界
	checkSpan := func(off, count, stride uint64) bool {
		return off >= desktopHeaderSize && off+count*stride <= uint64(dd.strPoolOff)
	}
	if !checkSpan(uint64(dd.wubiKeyOff), uint64(dd.wubiKeyCount), 12) ||
		!checkSpan(uint64(dd.pyKeyOff), uint64(dd.pyKeyCount), 12) ||
		!checkSpan(uint64(dd.initKeyOff), uint64(dd.initKeyCount), 12) ||
		!checkSpan(uint64(dd.enEntryOff), uint64(dd.enCount), 12) ||
		!checkSpan(uint64(dd.w2wOff), uint64(dd.w2wCount), 12) ||
		!checkSpan(uint64(dd.c2pOff), uint64(dd.c2pCount), 12) {
		return nil, fmt.Errorf("corrupt table bounds")
	}

	if dd.pyKeyOff < dd.wubiEntryOff || (dd.pyKeyOff-dd.wubiEntryOff)%12 != 0 ||
		dd.initKeyOff < dd.pyEntryOff || (dd.initKeyOff-dd.pyEntryOff)%12 != 0 ||
		dd.enEntryOff < dd.initEntryOff || (dd.enEntryOff-dd.initEntryOff)%16 != 0 {
		return nil, fmt.Errorf("corrupt entry table layout")
	}
	if uint64(dd.wubiEntryOff) < uint64(dd.wubiKeyOff)+uint64(dd.wubiKeyCount)*12 ||
		uint64(dd.pyEntryOff) < uint64(dd.pyKeyOff)+uint64(dd.pyKeyCount)*12 ||
		uint64(dd.initEntryOff) < uint64(dd.initKeyOff)+uint64(dd.initKeyCount)*12 {
		return nil, fmt.Errorf("overlapping table layout")
	}

	dd.wubiEntries = int((dd.pyKeyOff - dd.wubiEntryOff) / 12)
	dd.pyEntries = int((dd.initKeyOff - dd.pyEntryOff) / 12)
	return dd, nil
}

// ---------- 只读查询方法（零 Go 堆常驻对象） ----------

func (dd *desktopDict) poolString(sOff uint32, sLen uint16) string {
	start := int(dd.strPoolOff + sOff)
	end := start + int(sLen)
	if start < int(dd.strPoolOff) || end > len(dd.data) {
		return ""
	}
	return string(dd.data[start:end])
}

func (dd *desktopDict) comparePoolBytes(sOff uint32, sLen uint16, target string) int {
	base := int(dd.strPoolOff + sOff)
	n := int(sLen)
	if base+n > len(dd.data) {
		return -1
	}
	minLen := n
	if len(target) < minLen {
		minLen = len(target)
	}
	for i := 0; i < minLen; i++ {
		a := dd.data[base+i]
		b := target[i]
		if a != b {
			if a < b {
				return -1
			}
			return 1
		}
	}
	switch {
	case n < len(target):
		return -1
	case n > len(target):
		return 1
	default:
		return 0
	}
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func (dd *desktopDict) comparePoolLowerBytes(sOff uint32, sLen uint16, lowerTarget string) int {
	base := int(dd.strPoolOff + sOff)
	n := int(sLen)
	if base+n > len(dd.data) {
		return -1
	}
	minLen := n
	if len(lowerTarget) < minLen {
		minLen = len(lowerTarget)
	}
	for i := 0; i < minLen; i++ {
		a := asciiLowerByte(dd.data[base+i])
		b := lowerTarget[i]
		if a != b {
			if a < b {
				return -1
			}
			return 1
		}
	}
	switch {
	case n < len(lowerTarget):
		return -1
	case n > len(lowerTarget):
		return 1
	default:
		return 0
	}
}

func (dd *desktopDict) poolHasPrefix(sOff uint32, sLen uint16, prefix string) bool {
	if int(sLen) < len(prefix) {
		return false
	}
	base := int(dd.strPoolOff + sOff)
	if base+len(prefix) > len(dd.data) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if dd.data[base+i] != prefix[i] {
			return false
		}
	}
	return true
}

func (dd *desktopDict) poolLowerHasPrefix(sOff uint32, sLen uint16, lowerPrefix string) bool {
	if int(sLen) < len(lowerPrefix) {
		return false
	}
	base := int(dd.strPoolOff + sOff)
	if base+len(lowerPrefix) > len(dd.data) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if asciiLowerByte(dd.data[base+i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func (dd *desktopDict) findKeyBucket(count, keyOff uint32, key string) (entryCount uint32, firstIdx uint32, found bool) {
	if dd == nil || count == 0 || key == "" {
		return 0, 0, false
	}
	lo, hi := 0, int(count)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		rec := int(keyOff) + mid*12
		sOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		sLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		cmp := dd.comparePoolBytes(sOff, sLen, key)
		if cmp == 0 {
			cnt := uint32(binary.LittleEndian.Uint16(dd.data[rec+6 : rec+8]))
			first := binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])
			return cnt, first, true
		}
		if cmp < 0 {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return 0, 0, false
}

func (dd *desktopDict) lowerBoundKey(count, keyOff uint32, prefix string) int {
	lo, hi := 0, int(count)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		rec := int(keyOff) + mid*12
		sOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		sLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		if dd.comparePoolBytes(sOff, sLen, prefix) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (dd *desktopDict) keyAt(keyOff uint32, idx int) (sOff uint32, sLen uint16) {
	rec := int(keyOff) + idx*12
	return binary.LittleEndian.Uint32(dd.data[rec : rec+4]),
		binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
}

func (dd *desktopDict) pyKeyStringByIdx(idx uint32) string {
	if dd == nil || idx >= dd.pyKeyCount {
		return ""
	}
	sOff, sLen := dd.keyAt(dd.pyKeyOff, int(idx))
	return dd.poolString(sOff, sLen)
}

func (dd *desktopDict) forEachWubi(code string, fn func(word string, weight int) bool) {
	if dd == nil {
		return
	}
	cnt, first, ok := dd.findKeyBucket(dd.wubiKeyCount, dd.wubiKeyOff, code)
	if !ok {
		return
	}
	for i := uint32(0); i < cnt; i++ {
		rec := int(dd.wubiEntryOff) + int(first+i)*12
		wOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		wLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		wt := int(int32(binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])))
		if !fn(dd.poolString(wOff, wLen), wt) {
			return
		}
	}
}

func (dd *desktopDict) forEachPinyin(key string, maxScan int, fn func(word string, weight int) bool) {
	if dd == nil {
		return
	}
	cnt, first, ok := dd.findKeyBucket(dd.pyKeyCount, dd.pyKeyOff, key)
	if !ok {
		return
	}
	limit := int(cnt)
	if maxScan > 0 && limit > maxScan {
		limit = maxScan
	}
	for i := 0; i < limit; i++ {
		rec := int(dd.pyEntryOff) + int(first+uint32(i))*12
		wOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		wLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		wt := int(int32(binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])))
		if !fn(dd.poolString(wOff, wLen), wt) {
			return
		}
	}
}

func (dd *desktopDict) forEachInitials(key string, maxScan int, fn func(word string, weight int, fullKey string) bool) {
	if dd == nil {
		return
	}
	cnt, first, ok := dd.findKeyBucket(dd.initKeyCount, dd.initKeyOff, key)
	if !ok {
		return
	}
	limit := int(cnt)
	if maxScan > 0 && limit > maxScan {
		limit = maxScan
	}
	for i := 0; i < limit; i++ {
		rec := int(dd.initEntryOff) + int(first+uint32(i))*16
		wOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		wLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		wt := int(int32(binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])))
		pyIdx := binary.LittleEndian.Uint32(dd.data[rec+12 : rec+16])
		if !fn(dd.poolString(wOff, wLen), wt, dd.pyKeyStringByIdx(pyIdx)) {
			return
		}
	}
}

func (dd *desktopDict) forEachEnglishPrefix(lowerPrefix string, fn func(word string, weight int) bool) {
	if dd == nil || dd.enCount == 0 || lowerPrefix == "" {
		return
	}
	lo, hi := 0, int(dd.enCount)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		rec := int(dd.enEntryOff) + mid*12
		sOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		sLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		if dd.comparePoolLowerBytes(sOff, sLen, lowerPrefix) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	for idx := lo; idx < int(dd.enCount); idx++ {
		rec := int(dd.enEntryOff) + idx*12
		sOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		sLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		if !dd.poolLowerHasPrefix(sOff, sLen, lowerPrefix) {
			break
		}
		wt := int(int32(binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])))
		if !fn(dd.poolString(sOff, sLen), wt) {
			return
		}
	}
}

func (dd *desktopDict) lookupKVTable(count, tableOff uint32, key string) (string, bool) {
	if dd == nil || count == 0 || key == "" {
		return "", false
	}
	lo, hi := 0, int(count)-1
	for lo <= hi {
		mid := int(uint(lo+hi) >> 1)
		rec := int(tableOff) + mid*12
		kOff := binary.LittleEndian.Uint32(dd.data[rec : rec+4])
		kLen := binary.LittleEndian.Uint16(dd.data[rec+4 : rec+6])
		cmp := dd.comparePoolBytes(kOff, kLen, key)
		if cmp == 0 {
			vLen := binary.LittleEndian.Uint16(dd.data[rec+6 : rec+8])
			vOff := binary.LittleEndian.Uint32(dd.data[rec+8 : rec+12])
			return dd.poolString(vOff, vLen), true
		}
		if cmp < 0 {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return "", false
}

func (dd *desktopDict) lookupWordToWubi(word string) (string, bool) {
	if dd == nil {
		return "", false
	}
	return dd.lookupKVTable(dd.w2wCount, dd.w2wOff, word)
}

func (dd *desktopDict) lookupCharToPinyin(ch string) (string, bool) {
	if dd == nil {
		return "", false
	}
	return dd.lookupKVTable(dd.c2pCount, dd.c2pOff, ch)
}

// ---------- 构建期逻辑（仅首次或词库源文件更新时执行） ----------

type desktopStringPool struct {
	buf    []byte
	offset map[string]uint32
}

func newDesktopStringPool() *desktopStringPool {
	return &desktopStringPool{
		buf:    make([]byte, 0, 2*1024*1024),
		offset: make(map[string]uint32, 200000),
	}
}

func (sp *desktopStringPool) intern(s string) (uint32, uint16) {
	if off, ok := sp.offset[s]; ok {
		return off, uint16(len(s))
	}
	off := uint32(len(sp.buf))
	sp.buf = append(sp.buf, s...)
	sp.offset[s] = off
	return off, uint16(len(s))
}

type desktopInitBuildEntry struct {
	word    string
	weight  int
	fullKey string
}

func parseWubiLine(line string) (code, word string, weight int, ok bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", 0, false
	}
	parts := strings.Fields(line)
	if len(parts) < 2 {
		return "", "", 0, false
	}
	weight = 100
	if len(parts) >= 3 {
		if w, err := strconv.Atoi(parts[2]); err == nil {
			weight = w
		}
	}
	return strings.ToLower(parts[0]), parts[1], weight, true
}

func parsePinyinLine(line string) (word string, syls []string, weight int, ok bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", nil, 0, false
	}
	var cols []string
	if strings.Contains(line, "\t") {
		for _, c := range strings.Split(line, "\t") {
			c = strings.TrimSpace(c)
			if c != "" {
				cols = append(cols, c)
			}
		}
	} else {
		cols = strings.Fields(line)
	}
	if len(cols) < 2 {
		return "", nil, 0, false
	}
	var sylsRaw string
	weight = 100
	if isASCIIPinyin(cols[0]) {
		sylsRaw = strings.ReplaceAll(strings.ToLower(cols[0]), "'", " ")
		word = cols[1]
		if len(cols) >= 3 {
			if w, err := strconv.Atoi(cols[2]); err == nil {
				weight = w
			}
		}
	} else {
		word = cols[0]
		if len(cols) >= 3 {
			if w, err := strconv.Atoi(cols[len(cols)-1]); err == nil {
				weight = w
				sylsRaw = strings.ToLower(strings.Join(cols[1:len(cols)-1], " "))
			} else {
				sylsRaw = strings.ToLower(strings.Join(cols[1:], " "))
			}
		} else {
			sylsRaw = strings.ToLower(cols[1])
		}
		sylsRaw = strings.ReplaceAll(sylsRaw, "'", " ")
	}
	syls = strings.Fields(sylsRaw)
	if len(syls) == 0 {
		return "", nil, 0, false
	}
	return word, syls, weight, true
}

func parseEnglishLine(line string) (word string, weight int, ok bool) {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", 0, false
	}
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return "", 0, false
	}
	weight = 100
	if len(parts) >= 2 {
		if w, err := strconv.Atoi(parts[1]); err == nil {
			weight = w
		}
	}
	return parts[0], weight, true
}

func dedupSortWordSlice(list []wordEntry) []wordEntry {
	out := dedupWordEntries(list)
	sort.Slice(out, func(i, j int) bool {
		if out[i].weight != out[j].weight {
			return out[i].weight > out[j].weight
		}
		return out[i].word < out[j].word
	})
	return out
}

func buildDesktopDict(wubiPath, pyPath, enPath string, fps [3]sourceFingerprint, outPath string) error {
	wubiMap := make(map[string][]wordEntry, 80000)
	wordToWubi := make(map[string]string, 90000)

	if f, err := os.Open(wubiPath); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			code, word, wt, ok := parseWubiLine(sc.Text())
			if !ok {
				continue
			}
			wubiMap[code] = append(wubiMap[code], wordEntry{word: word, weight: wt})
			if prev, exists := wordToWubi[word]; !exists || len(code) < len(prev) {
				wordToWubi[word] = code
			}
		}
		_ = f.Close()
	}

	pyMap := make(map[string][]wordEntry, 330000)
	initMap := make(map[string][]desktopInitBuildEntry, 150000)
	charToPinyin := make(map[string]string, 8500)

	if f, err := os.Open(pyPath); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			word, syls, wt, ok := parsePinyinLine(sc.Text())
			if !ok {
				continue
			}
			fullKey := strings.Join(syls, "")
			pyMap[fullKey] = append(pyMap[fullKey], wordEntry{word: word, weight: wt})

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
				be := desktopInitBuildEntry{word: word, weight: wt, fullKey: fullKey}
				initMap[k1] = append(initMap[k1], be)
				if k2 != k1 {
					initMap[k2] = append(initMap[k2], be)
				}
			}

			if utf8.RuneCountInString(word) == 1 {
				if _, exists := charToPinyin[word]; !exists {
					charToPinyin[word] = syls[0]
				}
			}
		}
		_ = f.Close()
	}

	enBest := make(map[string]int, 24000)
	if f, err := os.Open(enPath); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			word, wt, ok := parseEnglishLine(sc.Text())
			if !ok {
				continue
			}
			if prev, exists := enBest[word]; !exists || wt > prev {
				enBest[word] = wt
			}
		}
		_ = f.Close()
	}

	// 编码各段
	sp := newDesktopStringPool()

	type keyRec struct {
		strOff   uint32
		strLen   uint16
		count    uint16
		firstIdx uint32
	}
	type entryRec struct {
		strOff uint32
		strLen uint16
		weight int32
	}
	type initEntryRec struct {
		strOff   uint32
		strLen   uint16
		weight   int32
		pyKeyIdx uint32
	}
	type kvRec struct {
		kOff uint32
		kLen uint16
		vLen uint16
		vOff uint32
	}

	encodeWordMap := func(m map[string][]wordEntry) ([]keyRec, []entryRec, map[string]uint32) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		kRecs := make([]keyRec, 0, len(keys))
		eRecs := make([]entryRec, 0, len(keys))
		keyToIdx := make(map[string]uint32, len(keys))
		for _, k := range keys {
			list := dedupSortWordSlice(m[k])
			if len(list) == 0 {
				continue
			}
			if len(list) > 0xFFFF {
				list = list[:0xFFFF]
			}
			keyToIdx[k] = uint32(len(kRecs))
			kOff, kLen := sp.intern(k)
			first := uint32(len(eRecs))
			for _, e := range list {
				wOff, wLen := sp.intern(e.word)
				eRecs = append(eRecs, entryRec{strOff: wOff, strLen: wLen, weight: int32(e.weight)})
			}
			kRecs = append(kRecs, keyRec{
				strOff:   kOff,
				strLen:   kLen,
				count:    uint16(len(list)),
				firstIdx: first,
			})
		}
		return kRecs, eRecs, keyToIdx
	}

	wubiKeys, wubiEntries, _ := encodeWordMap(wubiMap)
	wubiMap = nil

	pyKeys, pyEntries, pyKeyToIdx := encodeWordMap(pyMap)
	pyMap = nil

	initKeyList := make([]string, 0, len(initMap))
	for k := range initMap {
		initKeyList = append(initKeyList, k)
	}
	sort.Strings(initKeyList)
	initKeys := make([]keyRec, 0, len(initKeyList))
	initEntries := make([]initEntryRec, 0, len(initKeyList)*4)
	for _, k := range initKeyList {
		raw := initMap[k]
		best := make(map[string]desktopInitBuildEntry, len(raw))
		for _, e := range raw {
			if prev, exists := best[e.word]; !exists || e.weight > prev.weight {
				best[e.word] = e
			}
		}
		list := make([]desktopInitBuildEntry, 0, len(best))
		for _, e := range best {
			list = append(list, e)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].weight != list[j].weight {
				return list[i].weight > list[j].weight
			}
			return list[i].word < list[j].word
		})
		if len(list) > maxDesktopInitialsEntries {
			list = list[:maxDesktopInitialsEntries]
		}
		if len(list) == 0 {
			continue
		}
		kOff, kLen := sp.intern(k)
		first := uint32(len(initEntries))
		for _, e := range list {
			wOff, wLen := sp.intern(e.word)
			pyIdx := pyKeyToIdx[e.fullKey]
			initEntries = append(initEntries, initEntryRec{
				strOff:   wOff,
				strLen:   wLen,
				weight:   int32(e.weight),
				pyKeyIdx: pyIdx,
			})
		}
		initKeys = append(initKeys, keyRec{
			strOff:   kOff,
			strLen:   kLen,
			count:    uint16(len(list)),
			firstIdx: first,
		})
	}
	initMap = nil
	pyKeyToIdx = nil

	type enBuild struct {
		word   string
		low    string
		weight int
	}
	enList := make([]enBuild, 0, len(enBest))
	for w, wt := range enBest {
		enList = append(enList, enBuild{word: w, low: strings.ToLower(w), weight: wt})
	}
	enBest = nil
	sort.Slice(enList, func(i, j int) bool {
		if enList[i].low != enList[j].low {
			return enList[i].low < enList[j].low
		}
		return enList[i].word < enList[j].word
	})
	enRecs := make([]entryRec, len(enList))
	for i, e := range enList {
		wOff, wLen := sp.intern(e.word)
		enRecs[i] = entryRec{strOff: wOff, strLen: wLen, weight: int32(e.weight)}
	}
	enList = nil

	encodeKVMap := func(m map[string]string) []kvRec {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		recs := make([]kvRec, len(keys))
		for i, k := range keys {
			kOff, kLen := sp.intern(k)
			vOff, vLen := sp.intern(m[k])
			recs[i] = kvRec{kOff: kOff, kLen: kLen, vLen: vLen, vOff: vOff}
		}
		return recs
	}

	w2wRecs := encodeKVMap(wordToWubi)
	wordToWubi = nil
	c2pRecs := encodeKVMap(charToPinyin)
	charToPinyin = nil

	// 计算各段偏移
	cur := uint32(desktopHeaderSize)
	wubiKeyOff := cur
	cur += uint32(len(wubiKeys) * 12)
	wubiEntryOff := cur
	cur += uint32(len(wubiEntries) * 12)

	pyKeyOff := cur
	cur += uint32(len(pyKeys) * 12)
	pyEntryOff := cur
	cur += uint32(len(pyEntries) * 12)

	initKeyOff := cur
	cur += uint32(len(initKeys) * 12)
	initEntryOff := cur
	cur += uint32(len(initEntries) * 16)

	enEntryOff := cur
	cur += uint32(len(enRecs) * 12)

	w2wOff := cur
	cur += uint32(len(w2wRecs) * 12)

	c2pOff := cur
	cur += uint32(len(c2pRecs) * 12)

	strPoolOff := cur

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.%d.tmp", outPath, os.Getpid())
	f, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 256*1024)

	var b4 [4]byte
	var b8 [8]byte
	writeU32 := func(v uint32) {
		binary.LittleEndian.PutUint32(b4[:], v)
		_, _ = bw.Write(b4[:])
	}
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(b8[:], v)
		_, _ = bw.Write(b8[:])
	}
	writeU16 := func(v uint16) {
		binary.LittleEndian.PutUint16(b4[:2], v)
		_, _ = bw.Write(b4[:2])
	}

	// Header (128 bytes)
	_, _ = bw.WriteString(desktopDictMagic)
	writeU32(desktopDictVersion)
	writeU32(0) // flags
	writeU32(0) // reserved
	for i := 0; i < 3; i++ {
		writeU64(uint64(fps[i].size))
		writeU64(uint64(fps[i].mtime))
	}
	writeU32(uint32(len(wubiKeys)))
	writeU32(wubiKeyOff)
	writeU32(wubiEntryOff)
	writeU32(uint32(len(pyKeys)))
	writeU32(pyKeyOff)
	writeU32(pyEntryOff)
	writeU32(uint32(len(initKeys)))
	writeU32(initKeyOff)
	writeU32(initEntryOff)
	writeU32(uint32(len(enRecs)))
	writeU32(enEntryOff)
	writeU32(uint32(len(w2wRecs)))
	writeU32(w2wOff)
	writeU32(uint32(len(c2pRecs)))
	writeU32(c2pOff)
	writeU32(strPoolOff)

	writeKeyTable := func(recs []keyRec) {
		for _, r := range recs {
			writeU32(r.strOff)
			writeU16(r.strLen)
			writeU16(r.count)
			writeU32(r.firstIdx)
		}
	}
	writeEntryTable := func(recs []entryRec) {
		for _, r := range recs {
			writeU32(r.strOff)
			writeU16(r.strLen)
			writeU16(0)
			writeU32(uint32(r.weight))
		}
	}

	writeKeyTable(wubiKeys)
	writeEntryTable(wubiEntries)
	writeKeyTable(pyKeys)
	writeEntryTable(pyEntries)
	writeKeyTable(initKeys)
	for _, r := range initEntries {
		writeU32(r.strOff)
		writeU16(r.strLen)
		writeU16(0)
		writeU32(uint32(r.weight))
		writeU32(r.pyKeyIdx)
	}
	writeEntryTable(enRecs)
	for _, r := range w2wRecs {
		writeU32(r.kOff)
		writeU16(r.kLen)
		writeU16(r.vLen)
		writeU32(r.vOff)
	}
	for _, r := range c2pRecs {
		writeU32(r.kOff)
		writeU16(r.kLen)
		writeU16(r.vLen)
		writeU32(r.vOff)
	}
	_, _ = bw.Write(sp.buf)

	if err := bw.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
