package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/upgrade"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const ocservRelease = protocol.OcservRelease
const installRecord = "/etc/ocservpilot/ocserv-install.json"

// 来自 ocserv-pkg 标签构建 53102924625，验收与节点共用，不信任下载站提供的摘要。
//
//go:embed ocserv.sha256
var ocservSums string

type installRecordData struct {
	Server  string `json:"server"`
	NodeID  int64  `json:"node_id"`
	Version string `json:"version"`
	ID      string `json:"id,omitempty"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
}

func StartOcservInstall() error {
	return startPackageUnit(true)
}

func readInstallFile(path string, target any) error {
	for _, name := range []string{filepath.Dir(path), path} {
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		if info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&0022 != 0 || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("首装路径不受 root 控制: %s", name)
		}
		if name == path && (!info.Mode().IsRegular() || info.Size() > 64<<10) {
			return fmt.Errorf("首装文件异常: %s", path)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("首装文件格式错误: %s", path)
	}
	return nil
}

func readInstallRecord() (installRecordData, error) {
	var permit installRecordData
	var cfg struct {
		Config
		Database string `json:"database"`
	}
	if err := readInstallFile("/etc/ocservpilot/agent.json", &cfg); err != nil {
		return permit, err
	}
	if err := readInstallFile(installRecord, &permit); err != nil {
		return permit, err
	}
	if !cfg.Bootstrap || cfg.NodeID <= 0 || cfg.NodeID != permit.NodeID || cfg.Server == "" || cfg.Server != permit.Server || permit.Version != ocservRelease {
		return permit, errors.New("ocserv 首装许可与节点或版本不符")
	}
	if permit.ID == "" && (permit.State == "ready" || permit.State == "revoked") {
		return permit, nil
	}
	if permit.State == "ready" {
		return permit, errors.New("未使用的许可含有任务 ID")
	}
	if id, err := uuid.Parse(permit.ID); err != nil || id == uuid.Nil || id.String() != permit.ID {
		return permit, errors.New("首装回执任务 ID 无效")
	}
	return permit, nil
}

func (p installRecordData) usable() bool {
	return p.State == "ready" || p.State == "failed"
}

// RevokeOcservInstall 由持有安装目录锁的卸载脚本调用。撤销不依赖 Agent 配置仍然有效。
func RevokeOcservInstall() error {
	if os.Geteuid() != 0 {
		return errors.New("撤销首装许可要求 root")
	}
	var p installRecordData
	if err := readInstallFile(installRecord, &p); err != nil || !p.usable() {
		return err
	}
	dir, err := os.Open(filepath.Dir(installRecord))
	if err != nil {
		return err
	}
	defer dir.Close()
	return p.save(dir, "revoked", p.Reason)
}

// CheckInstallPolicy 用于 doctor，已消费的回执可以在卸载后独立保留。
func CheckInstallPolicy(hasPolicy bool) error {
	p, err := readInstallRecord()
	if !hasPolicy && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !hasPolicy && p.usable() || hasPolicy && p.State == "revoked" {
		return errors.New("首装许可与 /etc/sudoers.d/ocservpilot-install 授权不一致")
	}
	return nil
}

func installPermit(id string) (installRecordData, error) {
	permit, err := readInstallRecord()
	if err != nil {
		return permit, err
	}
	if !permit.usable() || permit.ID == id {
		return permit, errors.New("ocserv 首装未获授权、已执行或需人工核查")
	}
	if _, err := os.Lstat("/etc/sudoers.d/ocservpilot-install"); err != nil {
		return permit, err
	}
	return permit, nil
}

// 同一份 root 文件既是一次性许可也是回执。进入包事务前必须确保持久化，崩溃后禁止重装。
func (p *installRecordData) save(dir *os.File, state, reason string) error {
	if state != "preparing" && state != "revoked" {
		if record, err := readInstallRecord(); err != nil || record != *p {
			return errors.Join(errors.New("首装许可已变更或无法读取"), err)
		}
	}
	p.State, p.Reason = state, reason
	return saveRecord(dir, installRecord, p)
}

func saveRecord(dir *os.File, path string, p any) error {
	f, err := os.CreateTemp(dir.Name(), ".ocserv-install-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(p); err == nil {
		err = f.Chmod(0644)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir.Name(), filepath.Base(path))); err != nil {
		return err
	}
	return dir.Sync()
}

type ocservPackage struct {
	name, digest, identity string
	rpm                    bool
}

func selectOcservPackage(setup protocol.OcservSetup) (ocservPackage, error) {
	var pkg ocservPackage
	version := setup.ExpectedVersion()
	if strings.Contains(version, "~") {
		pkg.name = "ocserv_" + strings.Replace(version, "~", ".", 1) + "_" + setup.Arch + ".deb"
		pkg.identity = "ocserv " + version + " " + setup.Arch
	} else if version != "" {
		arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[setup.Arch]
		pkg.rpm = true
		pkg.name = "ocserv-" + version + "." + arch + ".rpm"
		pkg.identity = "ocserv 0 " + arch + " GentleKingson/ocserv-pkg " + version
	}
	for line := range strings.Lines(ocservSums) {
		digest, name, _ := strings.Cut(strings.TrimSpace(line), "  ")
		if name != "" && name == pkg.name {
			pkg.digest = digest
			return pkg, nil
		}
	}
	return pkg, errors.New("此系统或架构没有核准的 ocserv 包")
}

func blankPackage(ctx context.Context) (ocservPackage, error) {
	setup, err := ProbeSetup(ctx)
	if err != nil {
		return ocservPackage{}, err
	}
	if setup == nil || setup.PackageVersion != "" {
		return ocservPackage{}, errors.New("已有 ocserv 软件包或服务")
	}
	return checkBlankHost(*setup)
}

func checkBlankHost(setup protocol.OcservSetup) (ocservPackage, error) {
	paths := []string{"/etc/ocserv", "/usr/local/etc/ocserv", "/etc/pam.d/ocserv", "/etc/pki/ocserv", "/var/lib/ocserv", "/run/ocserv.pid", "/run/occtl.socket"}
	for _, dir := range []string{"/usr/bin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin"} {
		paths = append(paths, dir+"/ocserv", dir+"/occtl")
	}
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return ocservPackage{}, fmt.Errorf("已有 ocserv 文件或无法核实: %s", path)
		}
	}
	if err := checkNoOcservProcess(); err != nil {
		return ocservPackage{}, err
	}
	return selectOcservPackage(setup)
}

func checkNoOcservProcess() error {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		name, err := os.ReadFile("/proc/" + entry.Name() + "/comm")
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // 进程已退出。
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(name)) == "ocserv" {
			return errors.New("已有 ocserv 进程")
		}
	}
	return nil
}

func (pkg ocservPackage) check(ctx context.Context, file string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if pkg.rpm {
		const query = `%{NAME} %{EPOCHNUM} %{ARCH} %{VENDOR} %{VERSION}-%{RELEASE}\n`
		if file == "" {
			cmd = exec.CommandContext(ctx, "/usr/bin/rpm", "-q", "--qf", query, "ocserv")
		} else {
			cmd = exec.CommandContext(ctx, "/usr/bin/rpm", "-qp", "--qf", query, file)
		}
	} else {
		const query = `${Package} ${Version} ${Architecture}`
		if file == "" {
			cmd = exec.CommandContext(ctx, "/usr/bin/dpkg-query", "-W", "-f=${Status} "+query, "ocserv")
			pkg.identity = "install ok installed " + pkg.identity
		} else {
			cmd = exec.CommandContext(ctx, "/usr/bin/dpkg-deb", "-W", "--showformat="+query, file)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("读取 ocserv 包信息: %w", err)
	}
	if strings.TrimSpace(string(out)) != pkg.identity {
		return errors.New("ocserv 包身份不匹配")
	}
	return nil
}

// InstallOcserv 仅由固定的临时单元调用，不读取 Agent 数据库，不接收下载地址和包管理器参数。
func InstallOcserv(ctx context.Context, id, version, deadline string) error {
	until, err := strconv.ParseInt(deadline, 10, 64)
	now, clockErr := ocserv.Monotonic()
	uid, parseErr := uuid.Parse(id)
	if os.Geteuid() != 0 || parseErr != nil || uid == uuid.Nil || uid.String() != id || version != ocservRelease ||
		err != nil || clockErr != nil || until <= now || until-now > int64(time.Minute) {
		return errors.New("首装请求无效或已过期")
	}
	dir, err := os.Open(filepath.Dir(installRecord))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("Agent 安装目录已锁定: %w", err)
	}
	p, err := installPermit(id)
	if err != nil {
		return err
	}
	p.ID = id
	if err = p.save(dir, "preparing", ""); err != nil {
		return err
	}
	state, err := p.install(ctx, dir)
	if state == "" {
		return err // 写入事务标记失败，保留现场。
	}
	reason := ""
	switch state {
	case "blocked":
		reason = "existing_install"
	case "digest_mismatch", "dependency_failed", "download_failed":
		reason, state = state, "failed"
	}
	return errors.Join(err, p.save(dir, state, reason))
}

func (p *installRecordData) install(ctx context.Context, dir *os.File) (string, error) {
	pkg, err := blankPackage(ctx)
	if err != nil {
		return "blocked", err
	}
	work, err := os.MkdirTemp("/var/cache", "ocservpilot-install-")
	if err != nil {
		return "failed", err
	}
	defer os.RemoveAll(work)
	file := filepath.Join(work, pkg.name)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "failed", err
	}
	hash := sha256.New()
	const base = "https://github.com/GentleKingson/ocserv-pkg/releases/download/" + ocservRelease + "/"
	err = upgrade.Fetch(ctx, base+pkg.name, io.MultiWriter(f, hash), 8<<20)
	if err = errors.Join(err, f.Close()); err != nil {
		return "download_failed", err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != pkg.digest {
		return "digest_mismatch", errors.New("ocserv 包 SHA-256 不匹配")
	}
	if err = pkg.check(ctx, file); err != nil {
		return "failed", err
	}
	// 先解析并下载依赖。此时尚未开始包事务，缺少软件源或依赖可以安全重试。
	var args []string
	var downloadOnly string
	if pkg.rpm {
		args = []string{"/usr/bin/dnf", "-y", "--setopt=install_weak_deps=False", "--setopt=obsoletes=False", "--setopt=exit_on_lock=True", "--setopt=timeout=30", "install", file}
		downloadOnly = "--downloadonly"
	} else {
		// 让 _apt 只读已核验的包。
		if err = os.Chmod(file, 0644); err != nil {
			return "failed", err
		}
		if err = os.Chmod(work, 0711); err != nil {
			return "failed", err
		}
		args = []string{"/usr/bin/apt-get", "-y", "--no-remove", "--no-install-recommends", "--no-upgrade", "-o", "Acquire::http::Timeout=30", "-o", "DPkg::Lock::Timeout=0", "install", file}
		downloadOnly = "--download-only"
	}
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l"}
	preCtx, stop := context.WithTimeout(ctx, 5*time.Minute)
	defer stop()
	preflight := exec.CommandContext(preCtx, args[0], append(args[1:], downloadOnly)...)
	preflight.Env = env
	if err = preflight.Run(); err != nil {
		return "dependency_failed", fmt.Errorf("ocserv 依赖预检失败，请检查包锁、软件源及依赖: %w", err)
	}
	current, err := blankPackage(ctx)
	if err != nil || current != pkg {
		return "blocked", errors.Join(errors.New("首装前复查未通过"), err)
	}
	if err = p.save(dir, "installing", ""); err != nil {
		return "", err
	}
	// 不能在 dpkg/rpm 写入途中强杀进程。
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	if err = cmd.Run(); err != nil {
		return "unknown", fmt.Errorf("安装 ocserv 失败，请检查本机包管理器记录: %w", err)
	}
	if err = pkg.check(ctx, ""); err != nil {
		return "unknown", err
	}
	for _, path := range []string{"/usr/sbin/ocserv", "/usr/bin/occtl"} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
			return "unknown", fmt.Errorf("ocserv 程序缺失或权限错误: %s", path)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err = exec.CommandContext(ctx, "/usr/bin/systemctl", "daemon-reload").Run(); err != nil {
		return "unknown", err
	}
	setup, err := ProbeSetup(ctx)
	if err != nil || setup == nil || setup.PackageVersion == "" {
		return "unknown", errors.Join(errors.New("无法确认 ocserv.service 已安装且未启动"), err)
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "ocserv.service", "-p", "UnitFileState", "--value").Output()
	if err != nil || strings.TrimSpace(string(out)) != "disabled" {
		return "unknown", errors.Join(errors.New("无法确认 ocserv.service 未设开机自启"), err)
	}
	return "success", nil
}
