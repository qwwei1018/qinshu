package dict

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qinshu/internal/config"
)

func setupTestDict(t *testing.T) (*Dictionary, string) {
	t.Helper()
	tmp := t.TempDir()
	repoData := filepath.Join("..", "..", "data")
	for _, f := range []string{"wubi86.txt", "pinyin.txt", "english.txt", "phrases.txt"} {
		raw, err := os.ReadFile(filepath.Join(repoData, f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), raw, 0o644); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}
	d := New(tmp)
	t.Cleanup(d.Close)
	return d, tmp
}

func TestSentenceCompositionAndPrefixSearch(t *testing.T) {
	d, _ := setupTestDict(t)
	rules := map[string]bool{"z_zh": true, "s_sh": true}

	cands := d.QueryPinyin("woshizhongguoren", true, rules, true, 10)
	if len(cands) == 0 || cands[0].Text != "我是中国人" || !cands[0].Composed {
		t.Fatalf("expected composed sentence '我是中国人', got %+v", cands)
	}

	cands2 := d.QueryPinyin("celue", false, nil, true, 10)
	found := false
	for _, c := range cands2 {
		if c.Text == "策略" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected celue -> '策略', got %+v", cands2)
	}

	cands3 := d.QueryPinyin("zhon", false, nil, true, 10)
	if len(cands3) == 0 {
		t.Fatalf("expected prefix suggestions for 'zhon'")
	}

	st := d.Stats()
	if st.WubiEntries < 200 || st.PinyinEntries < 400 || st.EnglishEntries < 100 || st.PhraseEntries < 5 {
		t.Fatalf("unexpected dict stats: %+v", st)
	}
}

func TestCustomPhrasesAndDynamicVars(t *testing.T) {
	d, _ := setupTestDict(t)

	// 测试内置短语 qs -> Qin书输入法
	qs := d.QueryPhrases("qs")
	if len(qs) == 0 || qs[0].Text != "Qin书输入法" || qs[0].Hint != "短语" {
		t.Fatalf("expected custom phrase 'Qin书输入法', got %+v", qs)
	}

	// 测试动态变量展开 fp -> 今日复盘：YYYY-MM-DD（星期X）
	fp := d.QueryPhrases("fp")
	if len(fp) == 0 || !strings.HasPrefix(fp[0].Text, "今日复盘：") || strings.Contains(fp[0].Text, "$year") {
		t.Fatalf("expected expanded dynamic phrase for fp, got %+v", fp)
	}

	// 测试运行时新增短语并持久化
	if err := d.AddPhrase("mytest", "自定义短语测试-$year"); err != nil {
		t.Fatalf("AddPhrase failed: %v", err)
	}
	mt := d.QueryPhrases("mytest")
	if len(mt) == 0 || !strings.HasPrefix(mt[0].Text, "自定义短语测试-20") {
		t.Fatalf("expected expanded added phrase, got %+v", mt)
	}
}

func TestImportFileAndDeduplication(t *testing.T) {
	d, tmp := setupTestDict(t)
	yamlPath := filepath.Join(tmp, "rime_wubi.yaml")
	content := "---\nname: test\n...\n测词\tceci\t900\n测词\tceci\t500\n"
	if err := os.WriteFile(yamlPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cnt, _, err := d.ImportFile("wubi", yamlPath)
	if err != nil || cnt != 2 {
		t.Fatalf("import failed: cnt=%d err=%v", cnt, err)
	}
	cands := d.QueryWubi("ceci", true, 10)
	matchCount := 0
	for _, c := range cands {
		if c.Text == "测词" {
			matchCount++
		}
	}
	if matchCount != 1 {
		t.Fatalf("expected deduplicated single '测词', got %d", matchCount)
	}
}

func TestDynamicFrequencySmartPromotionAndPersistence(t *testing.T) {
	d, tmp := setupTestDict(t)

	// 1. 拼音第 3 页候选（索引 >= 10）在选中 1~2 次后应迅速提前至首页甚至首位
	initial := d.QueryPinyin("shi", false, nil, false, 40)
	if len(initial) < 15 {
		t.Fatalf("expected >= 15 candidates for 'shi', got %d", len(initial))
	}
	target := initial[12].Text
	d.BoostSelection("pinyin", "shi", target, 12, 5)
	after1 := d.QueryPinyin("shi", false, nil, false, 40)
	pos1 := -1
	for i, c := range after1 {
		if c.Text == target {
			pos1 = i
			break
		}
	}
	if pos1 < 0 || pos1 >= 5 {
		t.Fatalf("expected page-3 char %q to jump to page 1 after 1 selection, got index %d", target, pos1)
	}
	d.BoostSelection("pinyin", "shi", target, pos1, 5)
	after2 := d.QueryPinyin("shi", false, nil, false, 40)
	if after2[0].Text != target {
		t.Fatalf("expected %q to reach #1 after 2nd selection, got #1=%q", target, after2[0].Text)
	}

	// 2. 简拼（如 zg）第 2/3 页词条被选中后也应提前并超越默认高权词
	jpInit := d.QueryPinyin("zg", false, nil, false, 40)
	if len(jpInit) < 10 {
		t.Fatalf("expected >= 10 initials candidates for 'zg', got %d", len(jpInit))
	}
	jpTarget := jpInit[8].Text
	d.BoostSelection("pinyin", "zg", jpTarget, 8, 5)
	jpAfter := d.QueryPinyin("zg", false, nil, false, 40)
	if jpAfter[0].Text != jpTarget {
		t.Fatalf("expected initials candidate %q to reach #1, got #1=%q", jpTarget, jpAfter[0].Text)
	}

	// 3. 英文补全也支持动态词频提前
	enInit := d.QueryEnglish("pro", 10)
	if len(enInit) < 5 {
		t.Fatalf("expected >= 5 english candidates for 'pro', got %d", len(enInit))
	}
	enTarget := enInit[4].Text
	d.BoostSelection("english", "pro", enTarget, 4, 5)
	d.BoostSelection("english", "pro", enTarget, 1, 5)
	enAfter := d.QueryEnglish("pro", 10)
	if enAfter[0].Text != enTarget {
		t.Fatalf("expected english candidate %q to reach #1, got #1=%q", enTarget, enAfter[0].Text)
	}

	// 4. 持久化落盘后重新加载词库仍保持首位
	d.FlushUserDict()
	reloaded := New(tmp)
	defer reloaded.Close()
	recheck := reloaded.QueryPinyin("shi", false, nil, false, 40)
	if len(recheck) == 0 || recheck[0].Text != target {
		t.Fatalf("expected persisted #1 %q after reload, got %+v", target, recheck[:3])
	}
}

func TestAnzuoFuzzyDirectMatch(t *testing.T) {
	d, _ := setupTestDict(t)
	cands := d.QueryPinyin("anzuo", true, config.DefaultFuzzyRules(), false, 10)
	if len(cands) == 0 || cands[0].Text != "安卓" {
		t.Fatalf("expected '安卓' as #1 for fuzzy 'anzuo', got %+v", cands)
	}
}

func TestHuizhouDirectMatch(t *testing.T) {
	d, _ := setupTestDict(t)
	cands := d.QueryPinyin("huizhou", true, config.DefaultFuzzyRules(), false, 10)
	if len(cands) == 0 || cands[0].Text != "惠州" {
		t.Fatalf("expected '惠州' as #1 for 'huizhou', got %+v", cands)
	}
}

func TestContinuousTwoWordCompositionWithOnShorthand(t *testing.T) {
	d, _ := setupTestDict(t)
	for _, input := range []string{"panzhongjiankong", "panzhonjiankong", "panzhonjiankon"} {
		cands := d.QueryPinyin(input, true, config.DefaultFuzzyRules(), false, 10)
		if len(cands) == 0 || cands[0].Text != "盘中监控" {
			t.Fatalf("QueryPinyin(%q): expected '盘中监控' as #1, got %+v", input, cands)
		}
	}
}

func TestIncrementalTypingNeverBlankForContinuousWords(t *testing.T) {
	d, _ := setupTestDict(t)
	rules := config.DefaultFuzzyRules()

	for _, full := range []string{"panzhongjiankong", "panzhonjiankong"} {
		for k := 2; k <= len(full); k++ {
			prefix := full[:k]
			cands := d.QueryPinyin(prefix, true, rules, false, 10)
			if len(cands) == 0 {
				t.Fatalf("QueryPinyin(%q) returned empty candidates mid-typing!", prefix)
			}
		}
	}

	cMid := d.QueryPinyin("panzhongj", true, rules, false, 10)
	if len(cMid) == 0 || !strings.HasPrefix(cMid[0].Text, "盘中") {
		t.Fatalf("QueryPinyin(\"panzhongj\"): expected #1 starting with '盘中', got %+v", cMid)
	}

	for _, half := range []string{"panzhongjiank", "panzhonjiank"} {
		cPred := d.QueryPinyin(half, true, rules, false, 10)
		if len(cPred) == 0 || !strings.HasPrefix(cPred[0].Text, "盘中") || cPred[0].Composed {
			t.Fatalf("QueryPinyin(%q): expected predicted '盘中...' (Composed=false), got %+v", half, cPred)
		}
	}

	for _, halfKo := range []string{"panzhongjianko", "panzhonjianko"} {
		cPred := d.QueryPinyin(halfKo, true, rules, false, 10)
		if len(cPred) == 0 || cPred[0].Text != "盘中监控" || cPred[0].Composed {
			t.Fatalf("QueryPinyin(%q): expected predicted '盘中监控' (Composed=false), got %+v", halfKo, cPred)
		}
	}

	cFull := d.QueryPinyin("panzhongjiankong", true, rules, false, 10)
	if len(cFull) == 0 || cFull[0].Text != "盘中监控" || !cFull[0].Composed {
		t.Fatalf("QueryPinyin(\"panzhongjiankong\"): expected '盘中监控' (Composed=true), got %+v", cFull)
	}

	if wubiCands := d.QueryPinyin("pvhj", true, rules, false, 10); len(wubiCands) != 0 {
		t.Fatalf("expected no pinyin candidates for 4-code wubi 'pvhj', got %+v", wubiCands)
	}
}

func TestWubiMultiCharProjectsToPinyinSync(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "wubi86.txt"), []byte("a 工\npvhj 安卓\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pinyin.txt"), []byte("安\tan\t2441\n卓\tzhuo\t1880\n工\tgong\t2000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "english.txt"), []byte("android\t1000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "phrases.txt"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	d := NewWithUserDir(dir, dir)
	defer d.Close()
	d.BoostWordBy("wubi", "pvhj", "安卓", 6000)
	d.BoostWordBy("wubi", "a", "工", 2000)

	if !d.HasSyncableData() {
		t.Fatal("expected HasSyncableData() to be true when multi-char wubi entry exists")
	}

	checkOps := func(label string, ops []DeltaOp) {
		foundProjected := false
		for _, op := range ops {
			if op.Source == "wubi" {
				t.Fatalf("%s: wubi source must not be exported to Android: %+v", label, op)
			}
			if op.Word == "工" {
				t.Fatalf("%s: single-char wubi word should not be projected: %+v", label, op)
			}
			if op.Kind == "freq" && op.Source == "pinyin" && op.Code == "anzhuo" && op.Word == "安卓" && op.Bonus == 6000 {
				foundProjected = true
			}
		}
		if !foundProjected {
			t.Fatalf("%s: expected projected pinyin op (anzhuo -> 安卓), got %+v", label, ops)
		}
	}

	snapOps, _ := d.ExportFullSnapshot(true)
	checkOps("snapshot", snapOps)
	deltaOps, _ := d.ExportDelta(0, true)
	checkOps("delta", deltaOps)
}

func TestTopKMultiCandidateAndBigramAssociation(t *testing.T) {
	d, dir := setupTestDict(t)
	rules := config.DefaultFuzzyRules()

	// 1. 学习前：panzhonjiank 应展开多条候选，同时包含「盘中健康」与「盘中监控」（带 Segments）
	cBeforeK := d.QueryPinyin("panzhonjiank", true, rules, false, 10)
	if len(cBeforeK) < 2 {
		t.Fatalf("expected >= 2 multi-word candidates for 'panzhonjiank', got %+v", cBeforeK)
	}
	foundJK, foundJKong := false, false
	for _, c := range cBeforeK {
		if c.Text == "盘中健康" && !c.Composed {
			foundJK = true
		}
		if c.Text == "盘中监控" && !c.Composed && len(c.Segments) == 2 && c.Segments[0] == "盘中" && c.Segments[1] == "监控" {
			foundJKong = true
		}
	}
	if !foundJK || !foundJKong {
		t.Fatalf("expected both '盘中健康' and '盘中监控' before learning, got %+v", cBeforeK)
	}

	// 2. 学习前：panzhongjian 也应给出 >= 2 条多候选（不再只是 1/1）
	cBeforeJian := d.QueryPinyin("panzhongjian", true, rules, false, 10)
	if len(cBeforeJian) < 2 {
		t.Fatalf("expected >= 2 candidates for 'panzhongjian', got %+v", cBeforeJian)
	}

	// 3. 记录搭配偏好：盘中 -> 监控
	d.RecordBigrams([]string{"盘中", "监控"})

	for _, mid := range []string{"panzhongj", "panzhongjian", "panzhonjiank", "panzhongjianko"} {
		cands := d.QueryPinyin(mid, true, rules, false, 10)
		if len(cands) == 0 || cands[0].Text != "盘中监控" || cands[0].Composed {
			t.Fatalf("after bigram learning, QueryPinyin(%q) expected #1='盘中监控' (Composed=false), got %+v", mid, cands)
		}
	}
	cFull := d.QueryPinyin("panzhongjiankong", true, rules, false, 10)
	if len(cFull) == 0 || cFull[0].Text != "盘中监控" || !cFull[0].Composed {
		t.Fatalf("after bigram learning, QueryPinyin(\"panzhongjiankong\") expected #1='盘中监控' (Composed=true), got %+v", cFull)
	}

	// 4. 验证落盘持久化与局域网增量导出/合并
	d.FlushUserDict()
	d2 := NewWithUserDir(dir, dir)
	defer d2.Close()
	cReloaded := d2.QueryPinyin("panzhonjiank", true, rules, false, 10)
	if len(cReloaded) == 0 || cReloaded[0].Text != "盘中监控" {
		t.Fatalf("expected reloaded dict to preserve bigram ranking for 'panzhonjiank', got %+v", cReloaded)
	}

	checkBigramOp := func(label string, ops []DeltaOp) {
		for _, op := range ops {
			if op.Kind == "freq" && op.Source == "bigram" && op.Code == "盘中" && op.Word == "监控" && op.Bonus >= 1800 {
				return
			}
		}
		t.Fatalf("%s: expected synced bigram op (盘中 -> 监控), got %+v", label, ops)
	}
	snap, _ := d.ExportFullSnapshot(true)
	checkBigramOp("snapshot", snap)
	delta, _ := d.ExportDelta(0, true)
	checkBigramOp("delta", delta)

	d3, _ := setupTestDict(t)
	if applied := d3.MergeDelta(delta); applied < 1 {
		t.Fatalf("expected MergeDelta to apply bigram op, got %d", applied)
	}
	cSynced := d3.QueryPinyin("panzhonjiank", true, rules, false, 10)
	if len(cSynced) == 0 || cSynced[0].Text != "盘中监控" {
		t.Fatalf("expected peer dict after MergeDelta to rank '盘中监控' #1, got %+v", cSynced)
	}
}

func TestUserPinyinEntryAddUpdateRemove(t *testing.T) {
	d, dir := setupTestDict(t)

	if err := d.AddPinyinEntry("测试词", "ce shi ci", 3000); err != nil {
		t.Fatalf("AddPinyinEntry: %v", err)
	}
	entries := d.UserPinyinEntries()
	if len(entries) != 1 || entries[0].Word != "测试词" || entries[0].Pinyin != "ceshici" || entries[0].Weight != 3000 {
		t.Fatalf("unexpected entries after add: %+v", entries)
	}
	cands := d.QueryPinyin("ceshici", true, nil, false, 5)
	if len(cands) == 0 || cands[0].Text != "测试词" {
		t.Fatalf("added word not queryable: %+v", cands)
	}

	if err := d.AddPinyinEntry("测试词", "CESHI'CI", 5000); err != nil {
		t.Fatalf("update: %v", err)
	}
	entries = d.UserPinyinEntries()
	if len(entries) != 1 || entries[0].Weight != 5000 || entries[0].Pinyin != "ceshici" {
		t.Fatalf("unexpected entries after update: %+v", entries)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "pinyin_extra.txt"))
	if err != nil || !strings.Contains(string(raw), "测试词\tceshici\t5000") {
		t.Fatalf("user dict file not persisted: %q, err=%v", raw, err)
	}

	if err := d.RemovePinyinEntry("测试词", "ceshici"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := d.UserPinyinEntries(); len(got) != 0 {
		t.Fatalf("expected no entries after remove, got %+v", got)
	}
}

func TestUserWubiEntryAddUpdateRemove(t *testing.T) {
	d, dir := setupTestDict(t)

	if err := d.AddWubiEntry("测试词", "YXIP", 6000); err != nil {
		t.Fatalf("AddWubiEntry: %v", err)
	}
	entries := d.UserWubiEntries()
	if len(entries) != 1 || entries[0].Word != "测试词" || entries[0].Code != "yxip" || entries[0].Weight != 6000 {
		t.Fatalf("unexpected entries after add: %+v", entries)
	}
	cands := d.QueryWubi("yxip", false, 5)
	if len(cands) == 0 || cands[0].Text != "测试词" {
		t.Fatalf("added wubi word not queryable: %+v", cands)
	}

	for _, bad := range []string{"", "abcdz", "abcde", "ab1", "编码"} {
		if err := d.AddWubiEntry("坏词", bad, 6000); err == nil {
			t.Fatalf("expected invalid wubi code %q to be rejected", bad)
		}
	}
	if err := d.AddWubiEntry("带 空格", "aa", 6000); err == nil {
		t.Fatalf("expected word containing space to be rejected")
	}
	if got := d.UserWubiEntries(); len(got) != 1 {
		t.Fatalf("invalid entries should not be persisted, got %+v", got)
	}

	if err := d.AddWubiEntry("测试词", "yxip", 8000); err != nil {
		t.Fatalf("update: %v", err)
	}
	entries = d.UserWubiEntries()
	if len(entries) != 1 || entries[0].Weight != 8000 {
		t.Fatalf("unexpected entries after update: %+v", entries)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "wubi86_extra.txt"))
	if err != nil || !strings.Contains(string(raw), "yxip\t测试词\t8000") {
		t.Fatalf("user wubi file not persisted: %q, err=%v", raw, err)
	}

	if err := d.RemoveWubiEntry("测试词", "yxip"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := d.UserWubiEntries(); len(got) != 0 {
		t.Fatalf("expected no entries after remove, got %+v", got)
	}
	for _, c := range d.QueryWubi("yxip", false, 30) {
		if c.Text == "测试词" {
			t.Fatalf("removed wubi word still queryable: %+v", c)
		}
	}
}

func TestUserWubiEntryMergesExistingExtraFile(t *testing.T) {
	d, dir := setupTestDict(t)
	extra := filepath.Join(dir, "wubi86_extra.txt")

	// 模拟「下载十万大词库」脚本追加导入的内容：无文件头、含注释、重复行与缺省权重行
	if err := os.WriteFile(extra, []byte("# 旧注释\naa\t旧词\t200\nAA\t旧词\t300\nxx\t另一词\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Reload()

	entries := d.UserWubiEntries()
	if len(entries) != 2 {
		t.Fatalf("expected 2 deduped entries, got %+v", entries)
	}
	if entries[0].Code != "aa" || entries[0].Word != "旧词" || entries[0].Weight != 300 {
		t.Fatalf("expected dedup to keep max weight, got %+v", entries[0])
	}
	if entries[1].Code != "xx" || entries[1].Word != "另一词" || entries[1].Weight != 100 {
		t.Fatalf("expected entry without weight to default to 100, got %+v", entries[1])
	}

	if err := d.AddWubiEntry("新词", "bb", 6000); err != nil {
		t.Fatalf("AddWubiEntry: %v", err)
	}
	if err := d.RemoveWubiEntry("旧词", "aa"); err != nil {
		t.Fatalf("RemoveWubiEntry: %v", err)
	}
	raw, err := os.ReadFile(extra)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if strings.Contains(content, "旧词") || !strings.Contains(content, "xx\t另一词\t100") || !strings.Contains(content, "bb\t新词\t6000") {
		t.Fatalf("unexpected wubi86_extra.txt after edit: %q", content)
	}
	if got := d.UserWubiEntries(); len(got) != 2 {
		t.Fatalf("expected 2 entries after edit, got %+v", got)
	}
	if cands := d.QueryWubi("bb", false, 5); len(cands) == 0 || cands[0].Text != "新词" {
		t.Fatalf("added wubi word not queryable: %+v", cands)
	}
}

func TestBoostWordByDemotionAndClamp(t *testing.T) {
	d, _ := setupTestDict(t)

	if SelectionBoostDelta(0, 5) != 600 || SelectionBoostDelta(1, 5) != 1500 ||
		SelectionBoostDelta(5, 5) != 2500 || SelectionBoostDelta(3, 0) != 1500 {
		t.Fatalf("unexpected selection boost deltas: %d %d %d %d",
			SelectionBoostDelta(0, 5), SelectionBoostDelta(1, 5), SelectionBoostDelta(5, 5), SelectionBoostDelta(3, 0))
	}

	d.BoostWordBy("command", "fh", "「」", 20000)
	if got := d.GetUserBonus("command", "fh", "「」"); got != maxUserFreqBonus {
		t.Fatalf("expected boost capped at %d, got %d", maxUserFreqBonus, got)
	}
	d.BoostWordBy("command", "fh", "「」", -1500)
	if got := d.GetUserBonus("command", "fh", "「」"); got != maxUserFreqBonus-1500 {
		t.Fatalf("expected demotion by 1500, got %d", got)
	}
	d.BoostWordBy("command", "fh", "「」", -999999)
	if got := d.GetUserBonus("command", "fh", "「」"); got != 0 {
		t.Fatalf("expected bonus floored at 0, got %d", got)
	}
	d.BoostWordBy("command", "fh", "「」", 0)
	if got := d.GetUserBonus("command", "fh", "「」"); got != defaultBoostDelta {
		t.Fatalf("expected zero delta to fall back to default boost, got %d", got)
	}
}

func TestDesktopQDictCacheReuseInvalidationAndOplogCompact(t *testing.T) {
	d, tmp := setupTestDict(t)
	defer d.Close()
	if d.base == nil {
		t.Fatalf("expected desktop mmap cache to be active")
	}

	cachePath := filepath.Join(tmp, desktopDictCacheFileName)
	info1, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("expected cache file at %s: %v", cachePath, err)
	}

	// 验证五笔反查提示、拼音反查提示、英文大小写前缀、z 键通配均正常
	wb := d.QueryWubi("khlg", true, 10)
	if len(wb) == 0 || !strings.HasPrefix(wb[0].Hint, "拼:") {
		t.Fatalf("expected wubi candidate with pinyin hint for khlg, got %+v", wb)
	}
	py := d.QueryPinyin("zhong", false, nil, true, 10)
	hasWubiHint := false
	for _, c := range py {
		if strings.HasPrefix(c.Hint, "五:") {
			hasWubiHint = true
			break
		}
	}
	if !hasWubiHint {
		t.Fatalf("expected at least one pinyin candidate with wubi hint, got %+v", py)
	}
	zw := d.QueryWubi("kzl", false, 10)
	if len(zw) == 0 {
		t.Fatalf("expected z-wildcard wubi matches for kzl")
	}
	en := d.QueryEnglish("PR", 10)
	if len(en) == 0 || en[0].Text != strings.ToUpper(en[0].Text) {
		t.Fatalf("expected uppercase english prefix matches for PR, got %+v", en)
	}

	// 重新打开应直接复用缓存，不重写文件
	d2 := New(tmp)
	defer d2.Close()
	info2, err := os.Stat(cachePath)
	if err != nil || !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("expected cache reuse without rebuild: err=%v t1=%v t2=%v", err, info1.ModTime(), info2.ModTime())
	}

	// 写入重复 oplog 记录，验证重启自动压缩且保留最大 Bonus 与流水号
	oplog := filepath.Join(tmp, "sync_oplog.jsonl")
	rawLog := strings.Join([]string{
		`{"seq":1,"kind":"freq","source":"pinyin","code":"shi","word":"是","bonus":600,"updated_at_ms":100}`,
		`{"seq":2,"kind":"freq","source":"pinyin","code":"shi","word":"是","bonus":1800,"updated_at_ms":200}`,
		`{"seq":3,"kind":"freq","source":"pinyin","code":"wo","word":"我","bonus":600,"updated_at_ms":300}`,
	}, "\n") + "\n"
	if err := os.WriteFile(oplog, []byte(rawLog), 0o644); err != nil {
		t.Fatal(err)
	}
	d2.Reload()
	if d2.SyncSeq() != 3 {
		t.Fatalf("expected SyncSeq=3 after compact, got %d", d2.SyncSeq())
	}
	if len(d2.syncOps) != 2 {
		t.Fatalf("expected 2 compacted syncOps, got %d", len(d2.syncOps))
	}
	ops, _ := d2.ExportDelta(0, true)
	foundShi := false
	for _, op := range ops {
		if op.Code == "shi" && op.Word == "是" && op.Bonus == 1800 {
			foundShi = true
		}
	}
	if !foundShi {
		t.Fatalf("expected compacted oplog to keep latest bonus 1800 for shi->是, got %+v", ops)
	}

	// 修改内置 wubi86.txt 后 Reload 应自动重建缓存并命中新词
	d2.Close()
	wbPath := filepath.Join(tmp, "wubi86.txt")
	wbRaw, err := os.ReadFile(wbPath)
	if err != nil {
		t.Fatal(err)
	}
	wbRaw = append(wbRaw, []byte("\nqqqq\t缓存测试词\t9999\n")...)
	if err := os.WriteFile(wbPath, wbRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	d3 := New(tmp)
	defer d3.Close()
	hit := d3.QueryWubi("qqqq", false, 5)
	if len(hit) == 0 || hit[0].Text != "缓存测试词" {
		t.Fatalf("expected rebuilt cache to contain '缓存测试词', got %+v", hit)
	}
}
