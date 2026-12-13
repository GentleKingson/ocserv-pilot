package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/agent"
	"github.com/GentleKingson/ocserv-pilot/internal/storage"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"golang.org/x/sys/unix"
)

//go:embed deploy/sudoers/ocservpilot
var policy []byte

//go:embed deploy/disconnect-hook
var wrapper []byte

func allowedMode(actual, want os.FileMode) bool {
	if actual.Type() != want.Type() || actual&os.ModeSetuid != 0 || !actual.IsDir() && actual&os.ModeSetgid != 0 {
		return false
	}
	switch want {
	case os.ModeDir | 0770:
		return ocserv.SafeSpoolMode(actual)
	case 0755:
		return actual.Perm()&0022 == 0 && actual.Perm()&0111 == 0111
	case 0640:
		return actual.Perm()&0137 == 0 && actual.Perm()&0440 == 0440
	case 0644:
		return actual.Perm()&0133 == 0 && actual.Perm()&0400 != 0
	case 0440:
		return actual.Perm()&0137 == 0 && actual.Perm()&0400 != 0
	default:
		return actual == want
	}
}

// 保留行边界和指令（包括 sudoers 的 #include），忽略排版差异。
func directives(data []byte) string {
	var lines []string
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) > 0 {
			lines = append(lines, strings.Join(fields, " "))
		}
	}
	return strings.Join(lines, "\n")
}

func checkPath(path string, uid, gid uint32, mode os.FileMode) error {
	for p := path; ; p = filepath.Dir(p) {
		f, err := os.Lstat(p)
		if err != nil {
			return err
		}
		s := f.Sys().(*syscall.Stat_t)
		if p == path {
			if s.Uid != uid || s.Gid != gid || !allowedMode(f.Mode(), mode) {
				return fmt.Errorf("%s 要求 %d:%d %s", p, uid, gid, mode)
			}
		} else if !f.IsDir() || s.Uid != 0 || f.Mode().Perm()&0022 != 0 {
			return fmt.Errorf("父目录不受 root 独占控制: %s", p)
		}
		if p == "/" {
			return nil
		}
	}
}

func doctor(ctx context.Context, role string) error {
	binaryPath := "/usr/bin/ocpilot-" + role
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	name := "ocservpilot"
	if role == "server" {
		name += "-server"
	}
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	uid, e1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, e2 := strconv.ParseUint(u.Gid, 10, 32)
	groups, e3 := u.GroupIds()
	if e1 != nil || e2 != nil || e3 != nil || uid == 0 || gid == 0 {
		return errors.New("需要独立非 root 服务账户和专用组")
	}
	cred := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	for _, group := range groups {
		g, err := strconv.ParseUint(group, 10, 32)
		if err != nil || g == 0 {
			return errors.New("服务账户附加组无效或包含 root")
		}
		if g != gid {
			cred.Groups = append(cred.Groups, uint32(g))
		}
	}
	if err := errors.Join(checkPath(binaryPath, 0, 0, 0755),
		checkPath("/etc/ocservpilot/"+role+".json", 0, cred.Gid, 0640),
		checkPath("/usr/lib/systemd/system/ocservpilot-"+role+".service", 0, 0, 0644)); err != nil {
		return err
	}
	if role == "agent" {
		if err := errors.Join(checkPath(ocserv.OcctlPath(), 0, 0, 0755),
			checkPath(ocserv.Spool, 0, cred.Gid, os.ModeDir|0770),
			checkPath("/etc/ocservpilot/disconnect-hook", 0, 0, 0755),
			checkPath("/etc/sudoers.d/ocservpilot", 0, 0, 0440)); err != nil {
			return err
		}
		for path, want := range map[string][]byte{"/etc/sudoers.d/ocservpilot": policy, "/etc/ocservpilot/disconnect-hook": wrapper} {
			got, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if directives(got) != directives(want) {
				return fmt.Errorf("%s 指令与安装策略不一致", path)
			}
		}
		if err := exec.CommandContext(ctx, "/usr/sbin/visudo", "-c").Run(); err != nil {
			return fmt.Errorf("visudo -c: %w", err)
		}
		for _, action := range []string{"collect", "execute"} {
			if err := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "-l", "-U", name, binaryPath, "privileged", action).Run(); err != nil {
				return fmt.Errorf("未确认 privileged %s 授权: %w", action, err)
			}
		}
	}
	fmt.Println("安装路径、属主和权限符合模板")
	cmd := exec.CommandContext(ctx, binaryPath, "doctor", role)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	cmd.Dir, cmd.Stdout, cmd.Stderr = "/", os.Stdout, os.Stderr
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "OCP_DOCTOR_CHILD=1"}
	err = cmd.Run()
	if role == "agent" {
		err = errors.Join(err, checkJournal(ctx, cred))
	}
	return err
}

func serviceChecks(ctx context.Context, role, path string, cfg *agent.Config) error {
	if err := checkPath(filepath.Dir(path), uint32(os.Geteuid()), uint32(os.Getegid()), os.ModeDir|0700); err != nil {
		return err
	}
	if err := unix.Access(filepath.Dir(path), unix.R_OK|unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("数据库目录: %w", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		f, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !f.Mode().IsRegular() || f.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return fmt.Errorf("%s 缺失或属主、类型错误", path+suffix)
		}
	}
	db, err := storage.OpenExisting(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var actual string
	if err := db.QueryRow(`SELECT role FROM schema_version WHERE id=1`).Scan(&actual); err != nil || actual != role {
		return errors.New("数据库不可读或角色错误")
	}
	fmt.Println("服务账户可读取配置和数据库")
	if role == "server" {
		var initialized bool
		if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM admins WHERE id=1)`).Scan(&initialized); err != nil {
			return err
		}
		if !initialized {
			return errors.New("请以中心服务账户执行 admin reset-password")
		}
		return nil
	}
	clock, centerErr := agent.CheckCenter(ctx, db, cfg)
	if centerErr == nil {
		fmt.Printf("HTTPS 认证通过，节点相对中心偏差 %+.3fs，RTT %.3fs\n", clock.Offset, clock.RTT)
		if clock.Warning() {
			fmt.Println("告警：扣除半程延迟后时钟偏差超过 30 秒")
		}
	}
	users, err := agent.SampleUsers(ctx)
	if err != nil {
		err = fmt.Errorf("users 采集或解析失败: %w", err)
	} else if len(users) == 0 {
		fmt.Println("未验证：无在线连接，无法检查连接字段与 TUN sysfs")
	} else {
		for _, s := range users {
			if s.ReadErr != nil {
				err = errors.New("TUN sysfs 读取失败")
				break
			}
		}
		if err == nil {
			fmt.Printf("%d 条在线连接身份字段与 TUN 计数可读\n", len(users))
		}
	}
	return errors.Join(centerErr, err, unix.Access(ocserv.Spool, unix.R_OK|unix.W_OK|unix.X_OK))
}

func checkJournal(ctx context.Context, cred *syscall.Credential) error {
	start := time.Now().Unix()
	pids := make(map[string]bool)
	var control string
	for _, action := range []string{"users", "status", "bans", "root", "control"} {
		args := []string{"-n", "/usr/bin/ocpilot-agent", "privileged", "collect"}
		switch action {
		case "root":
			args = []string{"-n", "/usr/bin/true"}
		case "control":
			// sudo -n 请求 root 时可能在认证阶段退出，同账户请求才直接检验策略拒绝日志。
			args = []string{"-n", "-u", "ocservpilot", "/usr/bin/true"}
		}
		probe, cancel := context.WithTimeout(ctx, 7*time.Second)
		cmd := exec.CommandContext(probe, "/usr/bin/sudo", args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
		cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
		cmd.Stdin = strings.NewReader(action)
		err := cmd.Run()
		cancel()
		if cmd.Process == nil || cmd.ProcessState.ExitCode() < 0 {
			return fmt.Errorf("sudo %s 未完成: %w", action, err)
		}
		pid := strconv.Itoa(cmd.Process.Pid)
		if action == "root" || action == "control" {
			if cmd.ProcessState.ExitCode() != 1 {
				return fmt.Errorf("sudo true %s 拒绝检查失败，退出码 %d", action, cmd.ProcessState.ExitCode())
			}
			if action == "control" {
				control = pid
			}
		} else if err != nil {
			return fmt.Errorf("sudo collect %s 失败，日志静默未验证: %w", action, err)
		} else {
			pids[pid] = true
		}
	}
	if err := exec.CommandContext(ctx, "/usr/bin/journalctl", "--sync").Run(); err != nil {
		return fmt.Errorf("未验证：无法同步 sudo journal: %w", err)
	}
	logs, err := exec.CommandContext(ctx, "/usr/bin/journalctl", "-q", "--no-pager", "-t", "sudo", "-o", "json", "--since", fmt.Sprintf("@%d", start), "--until", fmt.Sprintf("@%d", time.Now().Unix()+1)).Output()
	if err != nil {
		return fmt.Errorf("未验证：无法读取 sudo journal: %w", err)
	}
	if err := journalResult(logs, pids, control); err != nil {
		return err
	}
	fmt.Println("sudo 拒绝对照可见，三次采集 PID 无成功或 PAM 会话日志")
	return nil
}

func journalResult(logs []byte, pids map[string]bool, control string) error {
	seen := false
	for line := range bytes.Lines(logs) {
		var row struct {
			PID     string          `json:"_PID"`
			Message json.RawMessage `json:"MESSAGE"`
		}
		if json.Unmarshal(line, &row) != nil || row.PID == "" {
			return errors.New("未验证：sudo journal 格式异常")
		}
		if row.PID != control && !pids[row.PID] {
			continue
		}
		var message string
		if json.Unmarshal(row.Message, &message) != nil {
			var raw []byte
			if json.Unmarshal(row.Message, &raw) != nil {
				return errors.New("未验证：sudo journal 消息格式异常")
			}
			message = string(raw)
		}
		message = strings.TrimSpace(message)
		if message == "" {
			return errors.New("未验证：sudo journal 消息为空")
		}
		if row.PID == control {
			// 对照进程已确认退出码为 1，校验策略说明非空及结构化目标。
			prefix, _, _ := strings.Cut(message, ";")
			_, reason, _ := strings.Cut(prefix, ":")
			user, command := "", ""
			for field := range strings.SplitSeq(message, ";") {
				field = strings.TrimSpace(field)
				if value, ok := strings.CutPrefix(field, "USER="); ok {
					user = value
				}
				if value, ok := strings.CutPrefix(field, "COMMAND="); ok {
					command = value
				}
			}
			if strings.TrimSpace(reason) != "" && user == "ocservpilot" && command == "/usr/bin/true" {
				seen = true
			}
		}
		if pids[row.PID] && (strings.Contains(message, "COMMAND=") || strings.Contains(message, "(sudo:session)")) {
			return errors.New("采集产生 sudo 成功或 PAM 会话日志")
		}
	}
	if !seen {
		return errors.New("未验证：journal 缺少同窗口 sudo 拒绝对照，请核对 auth.log")
	}
	return nil
}
