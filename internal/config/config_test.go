package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadLegacyConfigPersistsLanSyncPin(t *testing.T) {
	baseDir := t.TempDir()
	dataDir := filepath.Join(baseDir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{"input_mode":"mixed","language":"zh","page_size":5}`
	cfgPath := filepath.Join(dataDir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	c1 := Load(baseDir)
	if len(c1.LanSyncPin) != 6 {
		t.Fatalf("expected 6-digit PIN, got %q", c1.LanSyncPin)
	}
	if c1.LanSyncPort != 47891 || !c1.LanSyncEnabled {
		t.Fatalf("unexpected lan sync defaults: port=%d enabled=%v", c1.LanSyncPort, c1.LanSyncEnabled)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"lan_sync_pin"`) {
		t.Fatalf("expected config.json to persist lan_sync_pin, got: %s", string(raw))
	}

	c2 := Load(baseDir)
	if c2.LanSyncPin != c1.LanSyncPin {
		t.Fatalf("PIN changed across reloads: %q vs %q", c1.LanSyncPin, c2.LanSyncPin)
	}
}

func TestMigrateLegacyUserFiles(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	if err := os.WriteFile(filepath.Join(src, "user_dict.json"), []byte(`{"pinyin":{"cs":{"测试":1200}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "phrases.txt"), []byte("gs=公司\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "config.json"), []byte(`{"lan_sync_pin":"496151"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sync_oplog.jsonl"), []byte(`{"seq":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "lan_sync_peers.json"), []byte(`{"server_id":"s1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// 系统内置词库不应被迁移进用户数据目录
	if err := os.WriteFile(filepath.Join(src, "wubi86.txt"), []byte("a 工\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 目标目录已有的文件不应被覆盖
	if err := os.WriteFile(filepath.Join(dst, "phrases.txt"), []byte("existing=保留\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	migrateLegacyUserFiles(src, dst)

	if got, err := os.ReadFile(filepath.Join(dst, "user_dict.json")); err != nil || !strings.Contains(string(got), "测试") {
		t.Fatalf("user_dict.json not migrated cleanly: %v %q", err, string(got))
	}
	if got, err := os.ReadFile(filepath.Join(dst, "phrases.txt")); err != nil || string(got) != "existing=保留\n" {
		t.Fatalf("existing phrases.txt should not be overwritten, got: %q", string(got))
	}
	if got, err := os.ReadFile(filepath.Join(dst, "config.json")); err != nil || !strings.Contains(string(got), "496151") {
		t.Fatalf("config.json not migrated: %v %q", err, string(got))
	}
	if _, err := os.Stat(filepath.Join(dst, "wubi86.txt")); !os.IsNotExist(err) {
		t.Fatalf("wubi86.txt should not be migrated to user dir")
	}
}

func TestIsInstalledDir(t *testing.T) {
	if !isInstalledDir(`C:\Program Files\QinShu`) {
		t.Fatal("expected Program Files\\QinShu to be detected as installed dir")
	}
	tmp := t.TempDir()
	if isInstalledDir(tmp) {
		t.Fatalf("expected temp dir %s not to be installed dir", tmp)
	}
	pfSub := filepath.Join(tmp, "Program Files", "QinShu")
	if err := os.MkdirAll(pfSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !isInstalledDir(pfSub) {
		t.Fatalf("expected %s to be detected as installed dir", pfSub)
	}
	if err := os.WriteFile(filepath.Join(pfSub, "portable.flag"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isInstalledDir(pfSub) {
		t.Fatalf("expected portable.flag to disable installed-dir mode")
	}
}
