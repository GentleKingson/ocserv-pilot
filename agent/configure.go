package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const configureRecord = "/etc/ocservpilot/ocserv-configure.json"
const configurePolicy = "/etc/sudoers.d/ocservpilot-configure"
const mainConfig = "/etc/ocserv/ocserv.conf"

type configureRequest struct {
	protocol.Identity
	ID       string
	Deadline int64
	Action   protocol.Configure
}

type configurePermit struct {
	Server                           string                `json:"server"`
	NodeID                           int64                 `json:"node_id"`
	Version                          string                `json:"version"`
	State                            string                `json:"state"`
	ID, Epoch, Install, Boot, Digest string                `json:",omitempty"`
	Until, Started                   int64                 `json:",omitempty"`
	Config                           *protocol.FirstConfig `json:",omitempty"`
	Exits                            []string              `json:",omitempty"`
}

func readConfigurePermit() (configurePermit, error) {
	var p configurePermit
	if err := readInstallFile(configureRecord, &p); err != nil {
		return p, err
	}
	install, err := readInstallRecord()
	if err != nil || p.NodeID != install.NodeID || p.Server != install.Server || p.Version != install.Version || p.Install != "" && p.Install != install.ID {
		return p, errors.Join(errors.New("首启许可与本机首装记录不符"), err)
	}
	switch p.State {
	case "ready", "revoked":
	case "preview", "starting", "started", "enabling", "enabled":
		if install.State != "success" || p.Install == "" || !validConfigureID(p.ID) || !validConfigureID(p.Epoch) || p.Config == nil || !p.Config.Valid() {
			return p, errors.New("首启回执无效")
		}
		if p.State == "preview" {
			if !validConfigureID(p.Boot) || p.Until <= 0 || len(p.Exits) != max(1, len(p.Config.Routes)) {
				return p, errors.New("首启预览无效")
			}
			for _, dev := range p.Exits {
				if !firstDevice.MatchString(dev) {
					return p, errors.New("首启预览出口无效")
				}
			}
		} else if p.Started <= 0 {
			return p, errors.New("首启时间无效")
		}
	default:
		return p, errors.New("首启许可状态无效")
	}
	return p, nil
}

func CheckConfigurePolicy(hasPolicy bool) error {
	if _, err := os.Lstat(configureRecord); !hasPolicy && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	p, err := readConfigurePermit()
	if err != nil || hasPolicy && p.State == "revoked" || !hasPolicy && (p.State == "ready" || p.State == "preview") {
		return errors.Join(errors.New("请核对首启许可与 ocservpilot-configure 授权"), err)
	}
	return nil
}

func (p configurePermit) currentPreview() bool {
	now, err := ocserv.Monotonic()
	boot, readErr := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return err == nil && readErr == nil && p.Boot == strings.TrimSpace(string(boot)) && now < p.Until
}

func (c *reporter) firstStatus(h *protocol.Heartbeat) (*protocol.FirstStatus, error) {
	if _, err := os.Lstat(configureRecord); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	p, err := readConfigurePermit()
	if err != nil || p.State == "revoked" || p.NodeID != c.id.NodeID || strings.TrimSuffix(p.Server, "/") != c.server || p.Epoch != "" && p.Epoch != c.id.EpochID {
		return nil, err
	}
	if _, err := os.Lstat(configurePolicy); errors.Is(err, os.ErrNotExist) {
		return nil, nil // 已撤销时仍保留已消费的首启回执。
	} else if err != nil {
		return nil, err
	}
	s := &protocol.FirstStatus{State: p.State, ID: p.ID}
	switch p.State {
	case "preview", "ready":
		if h.Ocserv == nil || h.Ocserv.State != "installed" {
			return nil, nil
		}
		if p.State == "preview" && p.currentPreview() {
			s.Config, s.Exits = p.Config, p.Exits
		} else {
			s.State, s.ID = "ready", ""
		}
	case "started":
		// 同一条首启后的实连必须在两个方向都产生流量，不能拼接不同连接的小时累计。
		var connected bool
		if err := c.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE started_at>=? AND counted_up>0 AND counted_down>0)`, p.Started).Scan(&connected); err != nil {
			return nil, err
		}
		if connected && h.Online != nil && !h.Partial && h.Ocserv == nil {
			s.State = "verified"
		}
	case "starting", "enabling":
		s.State = "unknown"
	}
	return s, nil
}

func validConfigureID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && value == id.String()
}

func (r configureRequest) timely() bool {
	now, err := ocserv.Monotonic()
	return err == nil && r.Deadline > now && r.Deadline-now <= int64(time.Minute)
}

func readPrivilegedRequest(name string, request any) error {
	if os.Geteuid() != 0 {
		return errors.New(name + "入口要求 root")
	}
	input := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 8193))
		if err != nil || len(data) > 8192 {
			data = nil
		}
		input <- data
	}()
	select {
	case data := <-input:
		// 此入口只由同一二进制调用，要求唯一的规范编码，拒绝重复字段和未知参数。
		if json.Unmarshal(data, request) != nil {
			return errors.New(name + "请求无效或已过期")
		}
		canonical, err := json.Marshal(request)
		if err != nil || !bytes.Equal(data, canonical) {
			return errors.New(name + "请求格式错误")
		}
	case <-time.After(time.Second):
		return errors.New(name + "请求超时")
	}
	return nil
}

func ConfigureOcserv(ctx context.Context) error {
	var r configureRequest
	if err := readPrivilegedRequest("首启", &r); err != nil {
		return err
	}
	if !validConfigureID(r.ID) || !validConfigureID(r.EpochID) || !r.Action.Valid() || !r.timely() {
		return errors.New("首启请求无效或已过期")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	code, err := r.run(ctx)
	if err != nil {
		slog.Error("ocserv 首启操作失败", "id", r.ID, "error", err)
	}
	_, err = fmt.Print(code)
	return err
}

func (r configureRequest) run(ctx context.Context) (string, error) {
	dir, err := os.Open(filepath.Dir(configureRecord))
	if err != nil {
		return "rejected", err
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return "rejected", err
	}
	if _, err := os.Lstat(configurePolicy); err != nil {
		return "rejected", err
	}
	p, err := readConfigurePermit()
	if err != nil || p.NodeID != r.NodeID || p.Epoch != "" && p.Epoch != r.EpochID || p.ID == r.ID {
		return "rejected", err
	}
	install, err := readInstallRecord()
	if err != nil || install.State != "success" {
		return "rejected", err
	}
	switch r.Action.Step {
	case "preview":
		if p.State != "ready" && p.State != "preview" {
			return "rejected", nil
		}
		if p.State == "preview" {
			p.State, p.ID, p.Config, p.Exits = "ready", "", nil, nil
			if err := saveRecord(dir, configureRecord, p); err != nil {
				return "unknown", err
			}
		}
		p.Config, p.Epoch, p.Install = r.Action.Config, r.EpochID, install.ID
	case "start":
		if p.State != "preview" || p.ID != r.Action.Ref || !p.currentPreview() {
			return "preview_changed", nil
		}
	case "enable":
		if p.State != "started" || p.ID != r.Action.Ref {
			return "rejected", nil
		}
	}
	setup, err := probePackage(ctx, false)
	if err != nil || setup.PackageVersion != setup.ExpectedVersion() {
		return "unit_changed", err
	}
	pkg, err := selectOcservPackage(*setup)
	if err != nil {
		return "unit_changed", err
	}
	if err := pkg.check(ctx, ""); err != nil {
		return "unit_changed", err
	}
	if r.Action.Step == "enable" {
		data, err := os.ReadFile(mainConfig)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != p.Digest || !standardUnit(ctx, "active", "disabled") || !firstHealthy(ctx, p.Config.Port, pkg.rpm) {
			return "unit_changed", err
		}
		if !r.timely() {
			return "expired", nil
		}
		p.State, p.ID = "enabling", r.ID
		if err := saveRecord(dir, configureRecord, p); err != nil {
			return "unknown", err
		}
		err = firstCommand(ctx, "/usr/bin/systemctl", "enable", "ocserv.service").Run()
		if err != nil || !standardUnit(ctx, "active", "enabled") {
			return "enable_failed", err
		}
		p.State = "enabled"
	} else {
		if !standardUnit(ctx, "inactive", "disabled") || checkNoOcservProcess() != nil {
			return "unit_changed", nil
		}
		original, candidate, evidence, exits, code := prepareFirstConfig(ctx, *p.Config, pkg.rpm)
		if code != "success" {
			return code, nil
		}
		digest := fmt.Sprintf("%x:%x:%s:%q", sha256.Sum256(original), sha256.Sum256(candidate), evidence, exits)
		if r.Action.Step == "preview" {
			boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
			now, clockErr := ocserv.Monotonic()
			if err != nil || clockErr != nil {
				return "unknown", errors.Join(err, clockErr)
			}
			p.State, p.ID, p.Digest, p.Exits = "preview", r.ID, digest, exits
			p.Boot, p.Until = strings.TrimSpace(string(boot)), now+int64(5*time.Minute)
		} else {
			if digest != p.Digest || !p.currentPreview() {
				return "preview_changed", nil
			}
			if !r.timely() {
				return "expired", nil
			}
			p.State, p.ID, p.Started, p.Digest = "starting", r.ID, time.Now().Unix(), fmt.Sprintf("%x", sha256.Sum256(candidate))
			if err := saveRecord(dir, configureRecord, p); err != nil {
				return "unknown", err
			}
			if code, err := r.start(ctx, original, candidate, p.Config.Port, pkg.rpm); code != "success" {
				return code, err
			}
			p.State = "started"
		}
	}
	if err := saveRecord(dir, configureRecord, p); err != nil {
		return "unknown", err
	}
	return "success", nil
}

func firstCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/sbin:/usr/bin:/bin", "LC_ALL=C", "HOME=/root"}
	return cmd
}

// 1.6.1-3 的 DEB 和 RPM 使用相同单元。检查 systemd 已加载的参数，拒绝本机覆盖。
func standardUnit(ctx context.Context, active, enabled string) bool {
	out, err := firstCommand(ctx, "/usr/bin/systemctl", "show", "ocserv.service", "-p", "FragmentPath,DropInPaths,ExecStart,NeedDaemonReload,ActiveState,UnitFileState").Output()
	if err != nil {
		return false
	}
	fields := map[string]string{}
	for line := range strings.Lines(string(out)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		fields[key] = value
	}
	path := fields["FragmentPath"]
	if path != "/usr/lib/systemd/system/ocserv.service" && path != "/lib/systemd/system/ocserv.service" {
		return false
	}
	for _, drop := range strings.Fields(fields["DropInPaths"]) {
		// 首次启动后可能已另行安装 Tuner。只在设置自启时接受已核实的官方保护。
		if active == "active" && drop == tunerGuard && checkTuner(ctx) == nil && checkTunerRecovery(ctx) == nil {
			continue
		}
		if filepath.Dir(drop) != "/usr/lib/systemd/system/service.d" {
			return false
		}
	}
	data, err := os.ReadFile(path)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == "a680338e909f0ef23b83fb189c818ed8c264779d21599441e04d052fb9183757" &&
		fields["NeedDaemonReload"] == "no" && fields["ActiveState"] == active && fields["UnitFileState"] == enabled &&
		strings.Contains(fields["ExecStart"], "argv[]=/usr/sbin/ocserv --log-stderr --foreground --pid-file /run/ocserv.pid --config /etc/ocserv/ocserv.conf ;")
}

func firstHealthy(ctx context.Context, port int, rpm bool) bool {
	status, err := firstCommand(ctx, "/usr/bin/occtl", "--json", "show", "status").Output()
	var service struct {
		Started int64 `json:"raw_up_since"`
	}
	if err != nil || json.Unmarshal(status, &service) != nil || service.Started <= 0 {
		return false
	}
	users, err := firstCommand(ctx, "/usr/bin/occtl", "--json", "show", "users").Output()
	if err != nil {
		return false
	}
	if _, err := ocserv.ParseUsers(users); err != nil {
		return false
	}
	pid, err := firstCommand(ctx, "/usr/bin/systemctl", "show", "ocserv.service", "-p", "MainPID", "--value").Output()
	mainPID, parseErr := strconv.Atoi(strings.TrimSpace(string(pid)))
	if err != nil || parseErr != nil || mainPID <= 0 {
		return false
	}
	out, err := firstCommand(ctx, ssPath(rpm), "-Hlnutp", "sport", "=", ":"+strconv.Itoa(port)).Output()
	var tcp, udp bool
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, ",pid="+strconv.Itoa(mainPID)+",") {
			tcp = tcp || strings.HasPrefix(line, "tcp")
			udp = udp || strings.HasPrefix(line, "udp")
		}
	}
	return err == nil && tcp && udp
}

func (r configureRequest) start(ctx context.Context, original, candidate []byte, port int, rpm bool) (string, error) {
	dir, err := os.Open(filepath.Dir(mainConfig))
	if err != nil {
		return "unknown", err
	}
	defer dir.Close()
	backup, err := os.CreateTemp(dir.Name(), ".ocpilot-before-*")
	if err != nil {
		return "unknown", err
	}
	_, err = backup.Write(original)
	if err = errors.Join(err, backup.Sync(), backup.Close(), dir.Sync()); err != nil {
		return "unknown", err
	}
	if !standardUnit(ctx, "inactive", "disabled") || checkNoOcservProcess() != nil || !r.timely() {
		return "unit_changed", nil
	}
	if err := replaceFirstConfig(ctx, dir, original, candidate); err != nil {
		return "unknown", err
	}
	startErr := firstCommand(ctx, "/usr/bin/systemctl", "start", "ocserv.service").Run()
	// Type=simple 在进程真正监听前即返回。仅在明确已停且内容未变时恢复。
	for attempt := 0; attempt < 20; attempt++ {
		if standardUnit(ctx, "failed", "disabled") || standardUnit(ctx, "inactive", "disabled") {
			if err := checkNoOcservProcess(); err != nil {
				return "unknown", err
			}
			if err := replaceFirstConfig(ctx, dir, candidate, original); err != nil {
				return "unknown", err
			}
			return "start_restored", startErr
		}
		if standardUnit(ctx, "active", "disabled") && firstHealthy(ctx, port, rpm) {
			return "success", startErr
		}
		select {
		case <-ctx.Done():
			return "unknown", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "start_unverified", startErr
}

func replaceFirstConfig(ctx context.Context, dir *os.File, before, after []byte) error {
	path := filepath.Join(dir.Name(), filepath.Base(mainConfig))
	tmp, err := os.CreateTemp(dir.Name(), ".ocpilot-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	// 显式要求保留 SELinux 标签，避免 cp -a 在复制上下文失败时仍返回成功。
	attrs := "--preserve=mode,ownership,xattr"
	if _, err = tmp.Write(after); err == nil {
		if _, statErr := os.Stat("/sys/fs/selinux/enforce"); statErr == nil {
			attrs += ",context"
		} else if !errors.Is(statErr, os.ErrNotExist) {
			err = statErr
		}
	}
	if err == nil {
		err = firstCommand(ctx, "/usr/bin/cp", "--attributes-only", attrs, "--", path, tmp.Name()).Run()
	}
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, before) {
		return errors.Join(errors.New("配置已变化，保留现场"), err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return dir.Sync()
}
