package agent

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
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

const defaultAgentDB = "/var/lib/ocservpilot/agent/agent.db"

type upgradeRequest struct {
	ID, Version string
	Deadline    int64
}

func decodeUpgrade(data []byte, current string, now int64) (upgradeRequest, error) {
	var req upgradeRequest
	invalid := errors.New("升级请求无效")
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return req, invalid
	}
	fields := map[string]any{"ID": &req.ID, "Version": &req.Version, "Deadline": &req.Deadline}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return req, invalid
		}
		delete(fields, key)
	}
	tok, err := d.Token()
	id, parseErr := uuid.Parse(req.ID)
	if err != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		parseErr != nil || id == uuid.Nil || id.String() != req.ID || !protocol.NewerRelease(req.Version, current) ||
		req.Deadline <= now || req.Deadline-now > int64(time.Minute) {
		return req, invalid
	}
	return req, nil
}

// Upgrade 只等待固定名称的独立单元启动，不随 Agent 停服终止升级。
func Upgrade() error {
	if os.Geteuid() != 0 {
		return errors.New("升级入口要求 root")
	}
	input := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1025))
		if err != nil || len(data) > 1024 {
			data = nil
		}
		input <- data
	}()
	select {
	case data := <-input:
		now, err := ocserv.Monotonic()
		if err != nil {
			return err
		}
		req, err := decodeUpgrade(data, releaseVersion, now)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), min(10*time.Second, time.Duration(req.Deadline-now)))
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--collect", "--unit=ocservpilot-agent-upgrade",
			"--service-type=exec", "/usr/share/ocservpilot-agent/upgrade-agent", req.ID, req.Version, strconv.FormatInt(req.Deadline, 10))
		cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
		return cmd.Run()
	case <-time.After(time.Second):
		return errors.New("升级请求超时")
	}
}

func upgradeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) != 1 || via[0].URL.Host != "github.com" || req.URL.Scheme != "https" ||
		req.URL.User != nil || req.URL.Host != "release-assets.githubusercontent.com" {
		return errors.New("拒绝升级下载重定向")
	}
	return nil
}

func fetchUpgrade(ctx context.Context, url string, dst io.Writer, limit int64) error {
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

// DownloadUpgrade 仅由 root 单元在私有临时目录调用。截止时间限制启动，下载另设总时限。
func DownloadUpgrade(version, deadline, installed string) error {
	until, err := strconv.ParseInt(deadline, 10, 64)
	now, clockErr := ocserv.Monotonic()
	if os.Geteuid() != 0 || err != nil || clockErr != nil || until <= now || until-now > int64(time.Minute) ||
		!protocol.NewerRelease(version, releaseVersion) || installed != strings.Replace(releaseVersion, "-rc.", "~rc.", 1) {
		return errors.New("升级已过期或本机版本不匹配")
	}
	var cfg struct{ Database string }
	data, err := os.ReadFile("/etc/ocservpilot/agent.json")
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Database != defaultAgentDB {
		return errors.New("自动升级要求有效配置及默认数据库路径")
	}
	const repo = "GentleKingson/ocserv-pilot"
	tag := "v" + version
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var buf bytes.Buffer
	if err := fetchUpgrade(ctx, "https://api.github.com/repos/"+repo+"/releases/tags/"+tag, &buf, 1<<20); err != nil {
		return err
	}
	if !validUpgradeRelease(buf.Bytes(), tag) {
		return errors.New("要求标签和预发布标记匹配的不可变发布")
	}
	base := "https://github.com/" + repo + "/releases/download/" + tag + "/"
	buf.Reset()
	if err := fetchUpgrade(ctx, base+"SHA256SUMS", &buf, 64<<10); err != nil {
		return err
	}
	name := "ocservpilot-agent_" + version + "_" + runtime.GOARCH + ".deb"
	f, err := os.OpenFile("agent.deb", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = fetchUpgrade(ctx, base+name, io.MultiWriter(f, h), 64<<20)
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
