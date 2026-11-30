package updater

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.0.5", "2.0.4", 1},
		{"v2.0.5", "2.0.5", 0},
		{"2.0.4", "2.0.5", -1},
		{"2.0.10", "2.0.9", 1},
		{"2.1.0", "2.0.9.99", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckLatestIgnoresAndroidAndPicksHighestDesktopSetup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		releases := []ghRelease{
			{
				TagName: "android-v1.1.10",
				Name:    "Android",
				Assets: []ghAsset{
					{Name: "QinShu-IME-Android-android-v1.1.10.apk", BrowserDownloadURL: "https://example.com/app.apk"},
				},
			},
			{
				TagName: "v9.9.9",
				Draft:   true,
				Assets: []ghAsset{
					{Name: "QinShu-Setup-v9.9.9.exe", BrowserDownloadURL: "https://example.com/draft.exe"},
				},
			},
			{
				TagName: "v2.0.4",
				Name:    "Legacy Zip Only",
				Assets: []ghAsset{
					{Name: "QinShu-IME-TSF-Win11-Full-v2.0.4.zip", BrowserDownloadURL: "https://example.com/v2.0.4.zip"},
				},
			},
			{
				TagName: "v2.0.5",
				Name:    "Qin书输入法 v2.0.5",
				Body:    "新增一键安装包与词库隔离",
				HTMLURL: "https://github.com/qwwei1018/qinshu/releases/tag/v2.0.5",
				Assets: []ghAsset{
					{Name: "QinShu-Setup-v2.0.5.exe", Size: 8000000, BrowserDownloadURL: "https://example.com/QinShu-Setup-v2.0.5.exe"},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(releases)
	}))
	defer srv.Close()

	info, hasUpdate, err := CheckLatestFromURL(context.Background(), srv.URL, "2.0.4")
	if err != nil {
		t.Fatalf("CheckLatestFromURL failed: %v", err)
	}
	if !hasUpdate || info == nil || info.TagName != "v2.0.5" || info.SetupAssetName != "QinShu-Setup-v2.0.5.exe" {
		t.Fatalf("unexpected result: hasUpdate=%v info=%+v", hasUpdate, info)
	}

	_, hasUpdateSame, err := CheckLatestFromURL(context.Background(), srv.URL, "2.0.5")
	if err != nil || hasUpdateSame {
		t.Fatalf("expected no update when already on 2.0.5, got hasUpdate=%v err=%v", hasUpdateSame, err)
	}
}

func TestDownloadInstallerValidAndInvalidPE(t *testing.T) {
	oldMin := minInstallerBytes
	minInstallerBytes = 16
	defer func() { minInstallerBytes = oldMin }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/valid.exe":
			buf := make([]byte, 32)
			buf[0], buf[1] = 'M', 'Z'
			_, _ = w.Write(buf)
		default:
			_, _ = w.Write([]byte("<html>not an executable</html>"))
		}
	}))
	defer srv.Close()

	info := &ReleaseInfo{
		Version:        "2.0.5",
		SetupAssetName: "QinShu-Setup-test.exe",
		SetupAssetURL:  srv.URL + "/valid.exe",
	}
	path, err := DownloadInstaller(context.Background(), info)
	if err != nil {
		t.Fatalf("expected valid PE download to succeed, got %v", err)
	}
	defer os.Remove(path)
	if filepath.Base(path) != "QinShu-Setup-test.exe" {
		t.Fatalf("unexpected output path: %s", path)
	}

	badInfo := &ReleaseInfo{
		Version:        "2.0.5",
		SetupAssetName: "QinShu-Setup-bad.exe",
		SetupAssetURL:  srv.URL + "/bad.exe",
	}
	if _, err := DownloadInstaller(context.Background(), badInfo); err == nil {
		t.Fatal("expected invalid PE header to be rejected")
	}
}
