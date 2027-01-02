package upgrade

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

func upgradeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) != 1 || via[0].URL.Host != "github.com" || req.URL.Scheme != "https" ||
		req.URL.User != nil || req.URL.Host != "release-assets.githubusercontent.com" {
		return errors.New("拒绝升级下载重定向")
	}
	return nil
}

// Fetch 只用于程序内固定的 GitHub 地址，限制重定向、耗时和响应大小。
func Fetch(ctx context.Context, url string, dst io.Writer, limit int64) error {
	client := http.Client{CheckRedirect: upgradeRedirect, Timeout: 2 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errors.New("升级地址无效")
	}
	resp, err := client.Do(req)
	if err != nil {
		// 重定向地址含临时凭据，不能透传 URL 错误。
		return errors.New("GitHub 升级下载失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub 升级下载 HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if err != nil || n == 0 || n > limit {
		return errors.New("升级文件读取失败或大小异常")
	}
	return nil
}

func validUpgradeRelease(data []byte, tag string) bool {
	var r struct {
		Tag               string `json:"tag_name"`
		Immutable         bool
		Draft, Prerelease *bool
	}
	return json.Unmarshal(data, &r) == nil && r.Tag == tag && r.Immutable &&
		r.Draft != nil && !*r.Draft && r.Prerelease != nil && *r.Prerelease == strings.Contains(tag, "-rc.")
}

func rpmVersion(version string) string {
	if base, rc, ok := strings.Cut(version, "-rc."); ok {
		return base + "-0.rc." + rc
	}
	return version + "-1"
}

func packageName(role, version, current, installed, arch string, rpm bool) (string, error) {
	pkg := "ocservpilot-" + role
	if rpm {
		platform := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]
		if platform == "" || installed != rpmVersion(current) {
			return "", errors.New("RPM 架构或本机版本不匹配")
		}
		return pkg + "-" + rpmVersion(version) + "." + platform + ".rpm", nil
	}
	if installed != strings.Replace(current, "-rc.", "~rc.", 1) {
		return "", errors.New("DEB 本机版本不匹配")
	}
	return pkg + "_" + version + "_" + arch + ".deb", nil
}

// Download 由独立的 root 升级服务在私有工作目录调用，角色由命令入口固定。
func Download(role, version, current, installed, defaultDB string) error {
	if os.Geteuid() != 0 || !protocol.NewerRelease(version, current) {
		return errors.New("升级目标无效或本机版本不匹配")
	}
	marker, err := os.Lstat("/usr/share/ocservpilot-" + role + "/rpm")
	rpm := err == nil
	if rpm && !marker.Mode().IsRegular() || !rpm && !errors.Is(err, os.ErrNotExist) {
		return errors.New("本机安装包标记异常")
	}
	name, err := packageName(role, version, current, installed, runtime.GOARCH, rpm)
	if err != nil {
		return err
	}
	var cfg struct{ Database string }
	data, err := os.ReadFile("/etc/ocservpilot/" + role + ".json")
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Database != defaultDB {
		return errors.New("自动升级要求有效配置及默认数据库路径")
	}
	const repo = "GentleKingson/ocserv-pilot"
	tag := "v" + version
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var buf bytes.Buffer
	if err := Fetch(ctx, "https://api.github.com/repos/"+repo+"/releases/tags/"+tag, &buf, 1<<20); err != nil {
		return err
	}
	if !validUpgradeRelease(buf.Bytes(), tag) {
		return errors.New("要求标签和预发布标记匹配的不可变发布")
	}
	base := "https://github.com/" + repo + "/releases/download/" + tag + "/"
	buf.Reset()
	if err := Fetch(ctx, base+"SHA256SUMS", &buf, 64<<10); err != nil {
		return err
	}
	f, err := os.OpenFile(role+filepath.Ext(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = Fetch(ctx, base+name, io.MultiWriter(f, h), 64<<20)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	found := false
	for line := range strings.Lines(buf.String()) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == name {
			if found || fields[0] != fmt.Sprintf("%x", h.Sum(nil)) {
				return errors.New("升级包摘要不匹配或重复")
			}
			found = true
		}
	}
	if !found {
		return errors.New("升级包缺少摘要")
	}
	return nil
}
