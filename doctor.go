package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/agent"
	"github.com/GentleKingson/ocserv-pilot/internal/storage"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"golang.org/x/sys/unix"
)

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

func doctor(ctx context.Context, role string) (err error) {
	binaryPath := "/usr/bin/ocpilot-" + role
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	defer func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = errors.New("诊断超时（20 秒）")
		}
	}()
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
		if err := errors.Join(checkPath(ocserv.Spool, 0, cred.Gid, os.ModeDir|0770),
			checkPath("/etc/ocservpilot/disconnect-hook", 0, 0, 0755),
			checkPath("/usr/share/ocservpilot-agent/upgrade-agent", 0, 0, 0755),
			checkPath("/etc/sudoers.d/ocservpilot", 0, 0, 0440)); err != nil {
			return err
		}
		if err := exec.CommandContext(ctx, "/usr/sbin/visudo", "-c").Run(); err != nil {
			return fmt.Errorf("visudo -c: %w", err)
		}
		actions := []string{"collect", "execute", "upgrade"}
		for _, opt := range []struct {
			name  string
			check func(bool) error
		}{{"install", agent.CheckInstallPolicy}, {"configure", agent.CheckConfigurePolicy},
			{"tuner", func(enabled bool) error { return agent.CheckTunerPolicy(ctx, enabled) }}} {
			policy := "/etc/sudoers.d/ocservpilot-" + opt.name
			permit := "/etc/ocservpilot/ocserv-" + opt.name + ".json"
			file, err := os.Lstat(policy)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			hasPolicy := err == nil
			if err := opt.check(hasPolicy); err != nil {
				return err
			}
			if err := checkPath(permit, 0, 0, 0644); err != nil {
				if !hasPolicy && errors.Is(err, os.ErrNotExist) {
					continue
				}
				return err
			}
			if f, err := os.Lstat(permit); err != nil || f.Mode() != 0644 {
				return fmt.Errorf("%s 要求权限 0644", permit)
			}
			if !hasPolicy {
				continue
			}
			if err := checkPath(policy, 0, 0, 0440); err != nil {
				return err
			}
			if file.Mode() != 0440 {
				return fmt.Errorf("%s 要求权限 0440", policy)
			}
			rule, err := os.ReadFile(policy)
			if err != nil || string(rule) != "ocservpilot ALL=(root) NOPASSWD: /usr/bin/ocpilot-agent privileged "+opt.name+"-ocserv\n" {
				return fmt.Errorf("%s 授权与预期不符", policy)
			}
			actions = append(actions, opt.name+"-ocserv")
		}
		for _, action := range actions {
			if err := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "-l", "-U", name, binaryPath, "privileged", action).Run(); err != nil {
				return fmt.Errorf("未确认 privileged %s 授权: %w", action, err)
			}
		}
		fmt.Println("[通过] sudoers 语法及必要授权正常")
	}
	fmt.Println("[通过] 安装路径、属主和权限正常")
	cmd := exec.CommandContext(ctx, binaryPath, "doctor", role)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	cmd.Dir, cmd.Stdout, cmd.Stderr = "/", os.Stdout, os.Stderr
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "OCP_DOCTOR_CHILD=1"}
	return cmd.Run()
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
	db, err := storage.OpenReader(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var actual string
	if err := db.QueryRow(`SELECT role FROM schema_version WHERE id=1`).Scan(&actual); err != nil || actual != role {
		return errors.New("数据库不可读或角色错误")
	}
	fmt.Println("[通过] 服务账户可读取配置和数据库")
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
		fmt.Printf("[通过] HTTPS 认证通过，节点相对中心偏差 %+.3fs，RTT %.3fs\n", clock.Offset, clock.RTT)
		if clock.Warning() {
			fmt.Println("[告警] 扣除半程延迟后时钟偏差超过 30 秒")
		}
	}
	spoolErr := unix.Access(ocserv.Spool, unix.R_OK|unix.W_OK|unix.X_OK)
	if spoolErr != nil {
		spoolErr = fmt.Errorf("断线队列 %s: %w", ocserv.Spool, spoolErr)
	}
	var waiting bool
	if err := db.QueryRow(`SELECT waiting_for_ocserv FROM meta`).Scan(&waiting); err != nil {
		return errors.Join(centerErr, err, spoolErr)
	}
	if waiting {
		setup, err := agent.ProbeSetup(ctx)
		if err != nil {
			return errors.Join(centerErr, err, spoolErr)
		}
		if setup != nil {
			if setup.PackageVersion == "" {
				fmt.Println("[跳过] ocserv 未安装，跳过 occtl 和 TUN 检查")
			} else {
				fmt.Printf("[跳过] ocserv %s 尚未启动，跳过 users 和 TUN 检查\n", setup.PackageVersion)
				err = checkPath(ocserv.OcctlPath(), 0, 0, 0755)
			}
			return errors.Join(centerErr, err, spoolErr)
		}
	}
	if err := checkPath(ocserv.OcctlPath(), 0, 0, 0755); err != nil {
		return errors.Join(centerErr, err, spoolErr)
	}
	users, err := agent.SampleUsers(ctx)
	if err != nil {
		err = fmt.Errorf("users 采集或解析失败: %w", err)
	} else if len(users) == 0 {
		fmt.Println("[跳过] 无在线连接，跳过 TUN 检查")
	} else {
		for _, s := range users {
			if s.ReadErr != nil {
				err = errors.New("TUN sysfs 读取失败")
				break
			}
		}
		if err == nil {
			fmt.Printf("[通过] %d 条在线连接身份字段与 TUN 计数可读\n", len(users))
		}
	}
	return errors.Join(centerErr, err, spoolErr)
}
