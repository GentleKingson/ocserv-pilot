package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/GentleKingson/ocserv-pilot/agent"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/server"
)

const usage = `用法: ocpilot <命令> [选项]

服务
  server                启动中心服务
  agent                 启动节点服务

管理
  admin reset-password  初始化或重置管理员密码

诊断
  doctor server         检查中心安装和运行条件
  doctor agent          检查节点安装和运行条件

使用 ocpilot <命令> -h 或 --help 查看详细用法。

© 2026 GentleKingson。可按 AGPL-3.0-only 再分发，本软件不提供任何担保。
许可和对应源码地址见 /usr/share/doc/ocservpilot-{server,agent}/copyright。
`

type usageError string

func (e usageError) Error() string { return string(e) }

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" }

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		if _, ok := err.(usageError); ok {
			fmt.Fprintln(os.Stderr, "参数错误:", err)
			os.Exit(2)
		}
		if len(os.Args) > 1 && os.Args[1] == "doctor" {
			// 服务账户子进程已将诊断失败写入 stderr。
			if child, ok := err.(*exec.ExitError); !ok || child.ExitCode() != 1 {
				fmt.Fprintln(os.Stderr, "[失败]", strings.ReplaceAll(err.Error(), "\n", "\n[失败] "))
			}
		} else {
			slog.Error("启动失败", "error", err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || len(args) == 1 && isHelp(args[0]) {
		fmt.Print(usage)
		return nil
	}
	role := args[0]
	diagnose := role == "doctor"
	if diagnose {
		if len(args) == 2 && isHelp(args[1]) {
			fmt.Println("用法: ocpilot doctor <server|agent>\n\n以 root 身份运行诊断\n  server  检查中心安装和运行条件\n  agent   检查节点安装和运行条件")
			return nil
		}
		if len(args) < 2 || args[1] != "agent" && args[1] != "server" {
			return usageError("用法: ocpilot doctor <server|agent>")
		}
		if len(args) == 3 && isHelp(args[2]) {
			target := "中心"
			if args[1] == "agent" {
				target = "节点"
			}
			fmt.Printf("用法: ocpilot doctor %s\n\n以 root 身份检查%s的安装和运行条件。\n", args[1], target)
			return nil
		}
		if len(args) != 2 {
			return usageError("用法: ocpilot doctor " + args[1])
		}
		role, args = args[1], args[1:]
		if os.Geteuid() == 0 {
			return doctor(ctx, role)
		}
		if os.Getenv("OCP_DOCTOR_CHILD") != "1" {
			return errors.New("请由本机管理员以 root 运行 doctor")
		}
	}
	reset := role == "admin"
	if reset {
		if len(args) == 2 && isHelp(args[1]) {
			fmt.Println("用法: ocpilot admin reset-password [选项]\n\n以 ocservpilot-server 身份初始化或重置管理员密码。")
			return nil
		}
		if len(args) < 2 || args[1] != "reset-password" {
			return usageError("用法: ocpilot admin reset-password [选项]")
		}
		role, args = "server", args[1:]
	}
	var open func(string) (*sql.DB, error)
	switch role {
	case "hook":
		if len(args) != 2 || args[1] != "disconnect" {
			slog.Error("断线 Hook 参数无效")
			return nil
		}
		ocserv.Hook()
		return nil
	case "server-upgrade-download":
		if len(args) != 3 {
			return errors.New("内部命令参数无效")
		}
		return server.DownloadUpgrade(args[1], args[2])
	case "upgrade-download":
		if len(args) != 4 {
			return errors.New("内部命令参数无效")
		}
		return agent.DownloadUpgrade(args[1], args[2], args[3])
	case "ocserv-install-worker":
		if len(args) != 4 {
			return errors.New("内部命令参数无效")
		}
		return agent.InstallOcserv(ctx, args[1], args[2], args[3])
	case "ocserv-install-revoke":
		if len(args) != 1 {
			return errors.New("内部命令参数无效")
		}
		return agent.RevokeOcservInstall()
	case "privileged":
		if len(args) == 2 && args[1] == "tuner-ocserv" {
			return agent.TunerOcserv(ctx)
		}
		if len(args) == 2 && args[1] == "configure-ocserv" {
			return agent.ConfigureOcserv(ctx)
		}
		if len(args) == 2 && args[1] == "install-ocserv" {
			return agent.StartOcservInstall()
		}
		if len(args) == 2 && args[1] == "upgrade" {
			return agent.Upgrade()
		}
		if len(args) == 2 && args[1] == "execute" {
			return ocserv.Execute()
		}
		if len(args) != 2 || args[1] != "collect" {
			return errors.New("内部命令参数无效")
		}
		return ocserv.Collect()
	case "server":
		open = server.OpenDB
	case "agent":
		open = agent.OpenDB
	default:
		return usageError("未知命令或多余参数，请使用 ocpilot --help 查看可用命令")
	}

	command := role
	if reset {
		command = "admin reset-password"
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	defaultPath := "/etc/ocservpilot/" + role + ".json"
	path := flags.String("config", defaultPath, "配置文件")
	if err := flags.Parse(args[1:]); err == flag.ErrHelp {
		description := "启动中心服务"
		if reset {
			description = "以 ocservpilot-server 身份初始化或重置管理员密码"
		} else if role == "agent" {
			description = "启动节点服务"
		}
		fmt.Printf("用法: ocpilot %s [选项]\n\n%s。\n\n选项\n  -config <路径>  配置文件（默认 %s）\n", command, description, defaultPath)
		return nil
	} else if err != nil || flags.NArg() != 0 {
		return usageError("选项无效或存在多余参数，请使用 ocpilot " + command + " --help 查看选项")
	}
	if reset && os.Geteuid() == 0 {
		return errors.New("请以中心服务账户运行")
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if role == "agent" && (!info.Mode().IsRegular() || info.Mode().Perm()&0137 != 0) {
		return errors.New("节点配置权限过宽，要求 0600 或 0640")
	}
	var cfg struct {
		Listen   string `json:"listen"`
		Database string `json:"database"`
		*agent.Config
	}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		var fileErr *os.PathError
		var syntax *json.SyntaxError
		var mismatch *json.UnmarshalTypeError
		switch {
		case errors.As(err, &fileErr):
			return fmt.Errorf("配置读取失败: %w", fileErr)
		case errors.Is(err, io.ErrUnexpectedEOF):
			return errors.New("配置 JSON 不完整")
		case errors.As(err, &syntax):
			return fmt.Errorf("配置 JSON 语法错误，字节位置 %d", syntax.Offset)
		case errors.As(err, &mismatch):
			return fmt.Errorf("配置字段类型错误，字节位置 %d", mismatch.Offset)
		case errors.Is(err, io.EOF):
			return errors.New("配置文件为空")
		default:
			return errors.New("配置读取失败或包含未知字段")
		}
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("配置 JSON 对象后存在多余内容")
	}
	if !filepath.IsAbs(cfg.Database) {
		return errors.New("database 必须为绝对路径")
	}
	if role == "server" && cfg.Config != nil {
		return errors.New("中心配置含节点字段")
	}
	if role == "agent" && cfg.Listen != "" {
		return errors.New("节点配置不支持 listen")
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8080"
	}
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return errors.New("listen 要求回环 IP 和非零端口")
	}
	if diagnose {
		return serviceChecks(ctx, role, cfg.Database, cfg.Config)
	}
	if reset {
		fmt.Fprintln(os.Stderr, "正在打开中心数据库并检查迁移")
	}
	db, err := open(cfg.Database)
	if err != nil {
		return fmt.Errorf("打开或迁移 %s 数据库失败: %w", role, err)
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if reset {
		fmt.Fprintln(os.Stderr, "中心数据库已就绪，正在准备密码输入终端")
		return errors.Join(server.ResetPassword(ctx, db), db.Close())
	}
	if role == "server" {
		return errors.Join(server.Run(ctx, db, cfg.Database, cfg.Listen), db.Close())
	}
	return errors.Join(agent.Run(ctx, db, cfg.Config), db.Close())
}
