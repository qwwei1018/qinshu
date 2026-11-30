package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultReleasesAPI = "https://api.github.com/repos/qwwei1018/qinshu/releases?per_page=15"
	ReleasesPageURL    = "https://github.com/qwwei1018/qinshu/releases"
)

var minInstallerBytes int64 = 64 * 1024

// ReleaseInfo 描述 GitHub Releases 上最新的桌面端一键安装包信息。
type ReleaseInfo struct {
	TagName        string
	Version        string
	Name           string
	Body           string
	HTMLURL        string
	SetupAssetName string
	SetupAssetURL  string
	SetupAssetSize int64
}

type ghRelease struct {
	TagName    string    `json:"tag_name"`
	Name       string    `json:"name"`
	Body       string    `json:"body"`
	HTMLURL    string    `json:"html_url"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CompareVersions 按点分数字比较语义版本（忽略前缀 v/V），返回 -1 / 0 / 1。
func CompareVersions(a, b string) int {
	pa := parseVersionParts(a)
	pb := parseVersionParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func parseVersionParts(v string) []int {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return []int{0}
	}
	rawParts := strings.Split(s, ".")
	parts := make([]int, 0, len(rawParts))
	for _, p := range rawParts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			n = 0
		}
		parts = append(parts, n)
	}
	return parts
}

// CheckLatest 查询 GitHub Releases 获取桌面端最新一键安装包版本。
func CheckLatest(ctx context.Context, currentVersion string) (*ReleaseInfo, bool, error) {
	return CheckLatestFromURL(ctx, DefaultReleasesAPI, currentVersion)
}

// CheckLatestFromURL 从指定 Releases JSON API 地址检查更新（便于测试）。
func CheckLatestFromURL(ctx context.Context, apiURL, currentVersion string) (*ReleaseInfo, bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "QinShu-IME/"+strings.TrimSpace(currentVersion))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("GitHub API 返回 HTTP %d", resp.StatusCode)
	}

	var releases []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&releases); err != nil {
		return nil, false, err
	}

	var best *ReleaseInfo
	for _, rel := range releases {
		if rel.Draft || rel.Prerelease {
			continue
		}
		lowTag := strings.ToLower(strings.TrimSpace(rel.TagName))
		if !strings.HasPrefix(lowTag, "v") {
			continue
		}
		var setup *ghAsset
		for i := range rel.Assets {
			lowName := strings.ToLower(rel.Assets[i].Name)
			if strings.HasPrefix(lowName, "qinshu-setup-") && strings.HasSuffix(lowName, ".exe") {
				setup = &rel.Assets[i]
				break
			}
		}
		if setup == nil || setup.BrowserDownloadURL == "" {
			continue
		}
		cand := &ReleaseInfo{
			TagName:        rel.TagName,
			Version:        strings.TrimPrefix(strings.TrimPrefix(rel.TagName, "v"), "V"),
			Name:           rel.Name,
			Body:           rel.Body,
			HTMLURL:        rel.HTMLURL,
			SetupAssetName: setup.Name,
			SetupAssetURL:  setup.BrowserDownloadURL,
			SetupAssetSize: setup.Size,
		}
		if best == nil || CompareVersions(cand.Version, best.Version) > 0 {
			best = cand
		}
	}

	if best == nil {
		return nil, false, errors.New("未在 Releases 中找到桌面端一键安装包 (QinShu-Setup-*.exe)")
	}
	return best, CompareVersions(best.Version, currentVersion) > 0, nil
}

// DownloadInstaller 下载一键安装包到系统临时目录并校验 PE 文件头与文件大小。
func DownloadInstaller(ctx context.Context, info *ReleaseInfo) (string, error) {
	if info == nil || info.SetupAssetURL == "" || info.SetupAssetName == "" {
		return "", errors.New("安装包下载地址无效")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, info.SetupAssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "QinShu-IME/"+info.Version)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载安装包失败：HTTP %d", resp.StatusCode)
	}

	safeName := filepath.Base(info.SetupAssetName)
	dst := filepath.Join(os.TempDir(), safeName)
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(part)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(part)
		return "", closeErr
	}

	if n < minInstallerBytes {
		_ = os.Remove(part)
		return "", fmt.Errorf("安装包体积异常 (%d 字节)", n)
	}
	hdr := make([]byte, 2)
	rf, err := os.Open(part)
	if err != nil {
		_ = os.Remove(part)
		return "", err
	}
	_, readErr := io.ReadFull(rf, hdr)
	_ = rf.Close()
	if readErr != nil || hdr[0] != 'M' || hdr[1] != 'Z' {
		_ = os.Remove(part)
		return "", errors.New("下载文件不是有效的 Windows 可执行安装包 (MZ)")
	}

	_ = os.Remove(dst)
	if err := os.Rename(part, dst); err != nil {
		_ = os.Remove(part)
		return "", err
	}
	return dst, nil
}
