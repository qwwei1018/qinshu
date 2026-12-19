package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qinshu/internal/config"
	"qinshu/internal/dict"
)

func setupTestEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir data failed: %v", err)
	}
	repoData := filepath.Join("..", "..", "data")
	for _, fname := range []string{"wubi86.txt", "pinyin.txt", "english.txt", "phrases.txt"} {
		raw, err := os.ReadFile(filepath.Join(repoData, fname))
		if err != nil {
			t.Fatalf("read %s failed: %v", fname, err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, fname), raw, 0o644); err != nil {
			t.Fatalf("write %s failed: %v", fname, err)
		}
	}
	cfg := config.Default()
	d := dict.New(dataDir)
	eng := New(cfg, d, tmpDir)
	t.Cleanup(func() {
		eng.Flush()
		d.Close()
	})
	return eng, tmpDir
}

func typeSeq(eng *Engine, s string) string {
	var b strings.Builder
	for _, r := range s {
		act := eng.HandleKey(strings.ToLower(string(r)), r, false, false, false)
		if act.CommitText != "" {
			b.WriteString(act.CommitText)
		}
	}
	return b.String()
}

func TestWubiStandard86AndAutoCommit4thCode(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeWubi)

	eng.HandleKey("k", 'k', false, false, false)
	vs := eng.GetViewState()
	if !vs.Visible || len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "中" {
		t.Fatalf("expected '中' for wubi 'k', got %+v", vs.PageCandidates)
	}
	act := eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "中" {
		t.Fatalf("expected commit '中', got %q", act.CommitText)
	}

	// 标准 86 四码唯一自动上屏用例
	autoCommitCases := map[string]string{
		"dcgt": "万能五笔",
		"aawt": "工作",
		"ruuj": "拼音",
		"ltif": "输入法",
		"souj": "模糊音",
		"emsf": "股票",
		"uqjq": "交易",
		"watc": "人工智能",
		"tvey": "很",
		"stkg": "格",
		"skny": "可以",
	}
	for code, want := range autoCommitCases {
		eng.Clear()
		if out := typeSeq(eng, code); out != want {
			t.Errorf("standard wubi86 auto-commit %q: want %q, got %q", code, want, out)
		}
	}

	// 标准 86 存在正常重码或简码的词条：空格确认首选
	spaceCommitCases := map[string]string{
		"dwnn": "秦书",
		"wqvb": "你好",
		"khyy": "中文",
		"amyy": "英文",
		"wjjg": "但是",
		"tve":  "很",
		"sk":   "可",
	}
	for code, want := range spaceCommitCases {
		eng.Clear()
		typeSeq(eng, code)
		act := eng.HandleKey("Space", ' ', false, false, false)
		if act.CommitText != want {
			t.Errorf("standard wubi86 space-commit %q: want %q, got %q", code, want, act.CommitText)
		}
	}
}

func TestWubi5thCodePushCommitAndWildcard(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeWubi)
	eng.Config.AutoCommit4thCode = false

	typeSeq(eng, "khlg")
	act := eng.HandleKey("a", 'a', false, false, false)
	if act.CommitText != "中国" {
		t.Fatalf("expected 5th-code push commit '中国', got %q", act.CommitText)
	}
	vs := eng.GetViewState()
	if vs.Buffer != "a" || vs.PageCandidates[0].Text != "工" {
		t.Fatalf("expected buffer 'a' -> '工', got %+v", vs)
	}

	eng.Clear()
	typeSeq(eng, "dwnz")
	vs = eng.GetViewState()
	found := false
	for _, c := range vs.PageCandidates {
		if c.Text == "秦书" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected wildcard 'dwnz' to match '秦书', got %+v", vs.PageCandidates)
	}
}

func TestPinyinFuzzySentenceAndAutoLearn(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModePinyin)
	eng.Config.SetAllFuzzy(true)

	cases := []struct {
		input string
		want  string
	}{
		{"qinshu", "秦书"},
		{"wnwb", "万能五笔"},
		{"xi'an", "西安"},
		{"zongguo", "中国"},
		{"cengdu", "成都"},
		{"sanghai", "上海"},
		{"lanjing", "南京"},
		{"hujian", "福建"},
		{"funan", "湖南"},
		{"lenmin", "人民"},
		{"xingwen", "新闻"},
		{"chenxu", "程序"},
		{"liangxi", "联系"},
		{"guangxin", "关心"},
		{"celue", "策略"},
	}

	for _, tc := range cases {
		eng.Clear()
		cands := eng.Dict.QueryPinyin(tc.input, eng.Config.FuzzyEnabled, eng.Config.FuzzyRules, true, 40)
		found := false
		for _, c := range cands {
			if c.Text == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("pinyin/fuzzy input %q should match %q, got %+v", tc.input, tc.want, cands)
		}
	}

	eng.Clear()
	typeSeq(eng, "woshizhongguoren")
	act := eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "我是中国人" {
		t.Fatalf("expected composed commit '我是中国人', got %q", act.CommitText)
	}
	eng.Clear()
	typeSeq(eng, "woshizhongguoren")
	vs := eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "我是中国人" {
		t.Fatalf("expected auto-learned phrase '我是中国人', got %+v", vs.PageCandidates)
	}
}

func TestMixedModeCtrlSpaceCustomPhrasesAndQuickCommands(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeMixed)

	// 自定义短语 qs -> Qin书输入法
	typeSeq(eng, "qs")
	vs := eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "Qin书输入法" || vs.PageCandidates[0].Source != "phrase" {
		t.Fatalf("expected custom phrase 'Qin书输入法', got %+v", vs.PageCandidates)
	}
	eng.Clear()

	// Ctrl+Space 切换中英文
	actToggle := eng.HandleKey("Space", ' ', true, false, false)
	if !actToggle.Handled || eng.Config.Language != config.LangEn {
		t.Fatalf("expected Ctrl+Space to switch to English")
	}
	eng.HandleKey("Space", ' ', true, false, false)
	if eng.Config.Language != config.LangZh {
		t.Fatalf("expected second Ctrl+Space to switch back to Chinese")
	}

	// Delete 清空缓冲
	typeSeq(eng, "zh")
	eng.HandleKey("Delete", 0, false, false, false)
	if eng.HasActiveBuffer() {
		t.Fatalf("expected Delete to clear active buffer")
	}

	// 快捷星期 xq 与符号面板 fh
	typeSeq(eng, "xq")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) == 0 || !strings.HasPrefix(vs.PageCandidates[0].Text, "星期") {
		t.Fatalf("expected weekday command for xq, got %+v", vs.PageCandidates)
	}
	eng.Clear()

	typeSeq(eng, "fh")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "「」" {
		t.Fatalf("expected quick symbol panel for fh, got %+v", vs.PageCandidates)
	}
}

func TestSmartEmailAndURLRecognition(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeMixed)

	// 1. 邮箱智能后缀: zxc@ -> zxc@gmail.com, zxc@qq.com, zxc@163.com...
	typeSeq(eng, "zxc@")
	vs := eng.GetViewState()
	if vs.SmartMode != "email" || len(vs.PageCandidates) < 3 {
		t.Fatalf("expected email smart mode with domains, got %+v", vs)
	}
	if vs.PageCandidates[0].Text != "zxc@gmail.com" || vs.PageCandidates[1].Text != "zxc@qq.com" {
		t.Fatalf("expected gmail.com and qq.com top candidates, got %+v", vs.PageCandidates)
	}
	// 继续输入 q 过滤为 qq.com
	eng.HandleKey("q", 'q', false, false, false)
	vs = eng.GetViewState()
	if vs.PageCandidates[0].Text != "zxc@qq.com" {
		t.Fatalf("expected filtered zxc@qq.com, got %+v", vs.PageCandidates)
	}
	act := eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "zxc@qq.com" {
		t.Fatalf("expected commit zxc@qq.com, got %q", act.CommitText)
	}

	// 2. 网址协议自动补全: http -> http://, https://
	typeSeq(eng, "http")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) < 2 || vs.PageCandidates[0].Text != "http://" || vs.PageCandidates[1].Text != "https://" {
		t.Fatalf("expected http:// and https:// for 'http', got %+v", vs.PageCandidates)
	}
	// 输入 ':' 自动补全为 http:// 并进入网址补全模式
	eng.HandleKey("semicolon", ':', false, false, true)
	vs = eng.GetViewState()
	if vs.SmartMode != "url" || vs.Buffer != "http://" {
		t.Fatalf("expected auto-expanded http:// in url mode, got %+v", vs)
	}
	typeSeq(eng, "baidu")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "http://baidu.com" {
		t.Fatalf("expected http://baidu.com, got %+v", vs.PageCandidates)
	}
	eng.Clear()

	// 3. www. 网址补全
	typeSeq(eng, "www.google")
	vs = eng.GetViewState()
	if vs.SmartMode != "url" || len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "www.google.com" {
		t.Fatalf("expected www.google.com, got %+v", vs)
	}
}

func TestEnglishModeSmartCompletionEmailAndURL(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.Config.EnglishSmartCompletion = true
	eng.SetInputMode(config.ModeMixed)
	eng.ToggleLanguage()
	if eng.Config.Language != config.LangEn {
		t.Fatalf("expected LangEn after ToggleLanguage")
	}

	// 1. 英文智能单词补全：hel -> 候选含 hello，Tab 自动补全
	typeSeq(eng, "hel")
	vs := eng.GetViewState()
	if !vs.Visible || vs.Language != config.LangEn || len(vs.PageCandidates) < 2 {
		t.Fatalf("expected English smart candidates for 'hel', got %+v", vs)
	}
	if vs.PageCandidates[0].Text != "hel" {
		t.Fatalf("expected raw 'hel' first, got %+v", vs.PageCandidates[0])
	}
	act := eng.HandleKey("Tab", 0, false, false, false)
	if act.CommitText == "" || !strings.HasPrefix(act.CommitText, "hel") || act.CommitText == "hel" {
		t.Fatalf("expected Tab to commit smart English completion, got %q", act.CommitText)
	}

	// 2. 英文模式下空格默认上屏单词 + 空格，流畅连续打字
	typeSeq(eng, "world")
	act = eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "world " {
		t.Fatalf("expected 'world ', got %q", act.CommitText)
	}

	// 3. 英文模式下半角标点直接跟随单词上屏，空缓冲标点直通
	typeSeq(eng, "ok")
	act = eng.HandleKey("comma", ',', false, false, false)
	if act.CommitText != "ok," {
		t.Fatalf("expected half-width 'ok,', got %q", act.CommitText)
	}
	act = eng.HandleKey("period", '.', false, false, false)
	if act.Handled {
		t.Fatalf("expected empty-buffer punctuation in En mode to pass through")
	}

	// 4. 英文模式下智能邮箱 zxc@ -> gmail.com / qq.com
	typeSeq(eng, "zxc@")
	vs = eng.GetViewState()
	if vs.SmartMode != "email" || len(vs.PageCandidates) < 2 || vs.PageCandidates[0].Text != "zxc@gmail.com" {
		t.Fatalf("expected smart email in En mode, got %+v", vs)
	}
	act = eng.HandleKey("2", '2', false, false, false)
	if act.CommitText != "zxc@qq.com" {
		t.Fatalf("expected 'zxc@qq.com', got %q", act.CommitText)
	}

	// 5. 英文模式下智能网址 http:// 与 www.
	typeSeq(eng, "http")
	eng.HandleKey("semicolon", ':', false, false, true)
	typeSeq(eng, "baidu")
	vs = eng.GetViewState()
	if vs.SmartMode != "url" || len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "http://baidu.com" {
		t.Fatalf("expected http://baidu.com in En mode, got %+v", vs)
	}
	act = eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "http://baidu.com" {
		t.Fatalf("expected commit http://baidu.com, got %q", act.CommitText)
	}

	// 6. 中文模式下 4 字母邮箱前缀（如 test@）不被四码上屏吞掉
	eng.ToggleLanguage()
	typeSeq(eng, "test@")
	vs = eng.GetViewState()
	if vs.SmartMode != "email" || vs.Buffer != "test@" || vs.PageCandidates[0].Text != "test@gmail.com" {
		t.Fatalf("expected smart email for test@ in Zh mode, got %+v", vs)
	}

	// 7. 启用英文补全时，混合数字词（Passw0rd / Pass1word）也不再吞数字或加尾随空格
	eng.ToggleLanguage()
	typeSeq(eng, "Passw0rd")
	vs = eng.GetViewState()
	if vs.Buffer != "Passw0rd" || len(vs.PageCandidates) != 1 || vs.PageCandidates[0].Source != "literal" {
		t.Fatalf("expected literal candidate for Passw0rd in smart En mode, got %+v", vs)
	}
	act = eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "Passw0rd" {
		t.Fatalf("expected exact 'Passw0rd' without trailing space, got %q", act.CommitText)
	}

	typeSeq(eng, "Pass1word")
	act = eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "Pass1word" {
		t.Fatalf("expected exact 'Pass1word' without swallowing '1', got %q", act.CommitText)
	}
}

func TestEnglishPassthroughDefaultAndTempEnglishMixedWords(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeMixed)

	// 1. 默认英文模式为纯直通（方案 A）：零缓冲、零拦截，盲打 Passw0rd / Pass123! / k8s
	if eng.Config.EnglishSmartCompletion {
		t.Fatalf("expected EnglishSmartCompletion to default to false")
	}
	eng.ToggleLanguage()
	for _, r := range "Passw0rd! k8s v2.0" {
		act := eng.HandleKey(strings.ToLower(string(r)), r, false, false, r >= 'A' && r <= 'Z')
		if act.Handled {
			t.Fatalf("expected default LangEn passthrough for %q, got %+v", string(r), act)
		}
	}
	if eng.HasActiveBuffer() {
		t.Fatalf("expected empty buffer in default LangEn passthrough mode")
	}

	// 2. 中文模式下 Shift+大写触发 tempEnglish：支持数字 0-9 与半角符号，不错序、不吞数字、不翻页、不记入用户词频
	eng.ToggleLanguage()
	cases := []string{
		"Passw0rd",
		"Pass1word",
		"Pass@123!",
		"My_Pass-2026.a,b=c#9",
	}
	for _, word := range cases {
		eng.Clear()
		out := typeSeq(eng, word)
		if out != "" {
			t.Fatalf("expected %q to stay buffered in tempEnglish without premature commit, got %q", word, out)
		}
		vs := eng.GetViewState()
		if !vs.TempEnglish || vs.Buffer != word || len(vs.PageCandidates) != 1 || vs.PageCandidates[0].Source != "literal" {
			t.Fatalf("expected literal tempEnglish buffer %q, got %+v", word, vs)
		}
		act := eng.HandleKey("Space", ' ', false, false, false)
		if act.CommitText != word {
			t.Fatalf("expected Space to commit %q verbatim, got %q", word, act.CommitText)
		}
		if b := eng.Dict.GetUserBonus("english", strings.ToLower(word), word); b != 0 {
			t.Fatalf("expected password/literal %q not to be recorded in user dict, got bonus=%d", word, b)
		}
	}

	// 3. 退格删掉混合字符后应恢复英文词典联想
	eng.Clear()
	typeSeq(eng, "Pass0")
	if !eng.GetViewState().TempEnglish || len(eng.GetViewState().PageCandidates) != 1 {
		t.Fatalf("expected literal state for Pass0, got %+v", eng.GetViewState())
	}
	eng.HandleKey("BackSpace", 0, false, false, false)
	vs := eng.GetViewState()
	if vs.Buffer != "Pass" || len(vs.PageCandidates) < 2 {
		t.Fatalf("expected dict completions restored after deleting digit, got %+v", vs)
	}
}

func TestSmartCandidatePromotionAndFPBehavior(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeMixed)

	// 1. 混输模式下输入 "fp"：高频五笔二级简码 "过" 应排第 1，不再被未打过的短语 "今日复盘..." 压在第 3 位
	typeSeq(eng, "fp")
	vs := eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "过" {
		t.Fatalf("expected '过' at #1 for 'fp', got %+v", vs.PageCandidates)
	}
	act := eng.HandleKey("Space", ' ', false, false, false)
	if act.CommitText != "过" {
		t.Fatalf("expected Space to commit '过', got %q", act.CommitText)
	}

	// 2. 混输模式下拼音高频字/常用词应可反超碰撞的五笔词条（如 you -> 有 选中后反超 亦）
	eng.Clear()
	typeSeq(eng, "you")
	vs = eng.GetViewState()
	youIdx := -1
	for i, c := range vs.PageCandidates {
		if c.Text == "有" {
			youIdx = i
			break
		}
	}
	if youIdx < 0 {
		t.Fatalf("expected '有' on page 1 for 'you', got %+v", vs.PageCandidates)
	}
	if youIdx > 0 {
		if _, ok := eng.SelectCandidate(youIdx); !ok {
			t.Fatalf("SelectCandidate(%d) failed", youIdx)
		}
		typeSeq(eng, "you")
		vs = eng.GetViewState()
		if vs.PageCandidates[0].Text != "有" {
			t.Fatalf("expected '有' to promote to #1 for 'you', got #1=%q", vs.PageCandidates[0].Text)
		}
	}
	eng.Clear()

	// 3. 快捷命令碰撞词（如 fh -> 直 在符号面板后的第 3 页）选中后也应智能提前至首位
	typeSeq(eng, "fh")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "「」" {
		t.Fatalf("expected '「」' initially #1 for 'fh', got %+v", vs.PageCandidates)
	}
	zhiIdx := -1
	for p := 0; p < vs.TotalPages; p++ {
		cur := eng.GetViewState()
		for i, c := range cur.PageCandidates {
			if c.Text == "直" {
				zhiIdx = i
				break
			}
		}
		if zhiIdx >= 0 {
			break
		}
		eng.HandleKey("Page_Down", 0, false, false, false)
	}
	if zhiIdx < 0 {
		t.Fatalf("expected '直' in candidates for 'fh'")
	}
	eng.SelectCandidate(zhiIdx)
	typeSeq(eng, "fh")
	vs = eng.GetViewState()
	if vs.PageCandidates[0].Text != "直" {
		t.Fatalf("expected '直' to overtake '「」' after selection, got %+v", vs.PageCandidates)
	}
	eng.Clear()

	// 4. 第 3 页候选字通过翻页选中后应迅速提前至首页并置顶
	eng.SetInputMode(config.ModePinyin)
	typeSeq(eng, "shi")
	eng.HandleKey("Page_Down", 0, false, false, false)
	eng.HandleKey("Page_Down", 0, false, false, false)
	vs = eng.GetViewState()
	if vs.Page != 2 || len(vs.PageCandidates) < 3 {
		t.Fatalf("expected page 3 candidates for 'shi', got page=%d len=%d", vs.Page, len(vs.PageCandidates))
	}
	page3Word := vs.PageCandidates[2].Text
	if text, ok := eng.SelectCandidate(2); !ok || text != page3Word {
		t.Fatalf("expected to select %q from page 3, got %q ok=%v", page3Word, text, ok)
	}
	// 再次输入 shi，应在首页内即可看到；再选一次应跃升第 1
	typeSeq(eng, "shi")
	vs = eng.GetViewState()
	foundIdx := -1
	for i, c := range vs.PageCandidates {
		if c.Text == page3Word {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		t.Fatalf("expected %q on page 1 after 1 selection from page 3, got %+v", page3Word, vs.PageCandidates)
	}
	eng.SelectCandidate(foundIdx)
	typeSeq(eng, "shi")
	vs = eng.GetViewState()
	if vs.PageCandidates[0].Text != page3Word {
		t.Fatalf("expected %q to reach #1 after 2nd selection, got #1=%q", page3Word, vs.PageCandidates[0].Text)
	}
}

// 回归：符号面板与「直」的词频加分都已接近上限时，选用「直」仍须能反超到首位。
func TestSkippedCandidateIsDemotedWhenBothNearFreqCap(t *testing.T) {
	eng, _ := setupTestEngine(t)
	eng.SetInputMode(config.ModeWubi)
	const maxBonus = 15000
	d := eng.Dict
	d.BoostWordBy("command", "fh", "「」", maxBonus)
	d.BoostWordBy("wubi", "fh", "直", maxBonus-500)

	typeSeq(eng, "fh")
	vs := eng.GetViewState()
	if len(vs.PageCandidates) < 2 || vs.PageCandidates[0].Text != "「」" || vs.PageCandidates[1].Text != "直" {
		t.Fatalf("expected 「」 #1 and 直 #2 near freq cap, got %+v", vs.PageCandidates)
	}

	if text, ok := eng.SelectCandidate(1); !ok || text != "直" {
		t.Fatalf("expected to select 直 at #2, got %q ok=%v", text, ok)
	}
	if got := d.GetUserBonus("command", "fh", "「」"); got != maxBonus-1500 {
		t.Fatalf("expected skipped 「」 bonus to be demoted by 1500, got %d", got)
	}
	if got := d.GetUserBonus("wubi", "fh", "直"); got != maxBonus {
		t.Fatalf("expected 直 bonus capped at %d, got %d", maxBonus, got)
	}

	typeSeq(eng, "fh")
	vs = eng.GetViewState()
	if len(vs.PageCandidates) == 0 || vs.PageCandidates[0].Text != "直" {
		t.Fatalf("expected 直 to overtake 「」 after selection, got %+v", vs.PageCandidates)
	}

	// 选用首位候选时不回退其他候选
	if text, ok := eng.SelectCandidate(0); !ok || text != "直" {
		t.Fatalf("expected to select 直 at #1, got %q ok=%v", text, ok)
	}
	if got := d.GetUserBonus("command", "fh", "「」"); got != maxBonus-1500 {
		t.Fatalf("expected 「」 bonus unchanged when selecting #1, got %d", got)
	}
}

func TestSequentialAndPredictedCommitLearnsBigram(t *testing.T) {
	// 场景 1：连续独立上屏「盘中」+「监控」，应学成词对搭配，下次输半途直接置顶「盘中监控」
	eng1, _ := setupTestEngine(t)
	eng1.SetInputMode(config.ModePinyin)
	eng1.Config.SetAllFuzzy(true)

	typeSeq(eng1, "panzhong")
	vs1 := eng1.GetViewState()
	idxPZ := -1
	for i, c := range vs1.PageCandidates {
		if c.Text == "盘中" {
			idxPZ = i
			break
		}
	}
	if idxPZ < 0 {
		t.Fatalf("expected '盘中' on page 1 for panzhong, got %+v", vs1.PageCandidates)
	}
	eng1.SelectCandidate(idxPZ)

	typeSeq(eng1, "jiankong")
	vs2 := eng1.GetViewState()
	idxJK := -1
	for i, c := range vs2.PageCandidates {
		if c.Text == "监控" {
			idxJK = i
			break
		}
	}
	if idxJK < 0 {
		t.Fatalf("expected '监控' on page 1 for jiankong, got %+v", vs2.PageCandidates)
	}
	eng1.SelectCandidate(idxJK)

	typeSeq(eng1, "panzhonjiank")
	vs3 := eng1.GetViewState()
	if len(vs3.PageCandidates) == 0 || vs3.PageCandidates[0].Text != "盘中监控" {
		t.Fatalf("after sequential commit, expected #1='盘中监控' for panzhonjiank, got %+v", vs3.PageCandidates)
	}

	// 场景 2：在未学习过的情况下输入 panzhonjiank 并直接点选联想候选「盘中监控」，
	// 应记录词对搭配而不把残缺编码 'panzhonjiank' 写入 userFreq["pinyin"]。
	eng2, _ := setupTestEngine(t)
	eng2.SetInputMode(config.ModePinyin)
	eng2.Config.SetAllFuzzy(true)

	typeSeq(eng2, "panzhonjiank")
	vsPred := eng2.GetViewState()
	pickIdx := -1
	for i, c := range vsPred.PageCandidates {
		if c.Text == "盘中监控" {
			pickIdx = i
			break
		}
	}
	if pickIdx < 0 {
		t.Fatalf("expected '盘中监控' in predicted candidates for panzhonjiank, got %+v", vsPred.PageCandidates)
	}
	if got, ok := eng2.SelectCandidate(pickIdx); !ok || got != "盘中监控" {
		t.Fatalf("expected SelectCandidate to commit '盘中监控', got %q ok=%v", got, ok)
	}
	if b := eng2.Dict.GetUserBonus("pinyin", "panzhonjiank", "盘中监控"); b != 0 {
		t.Fatalf("expected half-typed code 'panzhonjiank' not to pollute pinyin userFreq, got bonus=%d", b)
	}
	if b := eng2.Dict.GetUserBonus("bigram", "盘中", "监控"); b <= 0 {
		t.Fatalf("expected bigram '盘中 -> 监控' to be recorded, got bonus=%d", b)
	}

	typeSeq(eng2, "panzhonjiank")
	vsAfter := eng2.GetViewState()
	if len(vsAfter.PageCandidates) == 0 || vsAfter.PageCandidates[0].Text != "盘中监控" {
		t.Fatalf("expected #1='盘中监控' after selecting predicted pair, got %+v", vsAfter.PageCandidates)
	}
}
