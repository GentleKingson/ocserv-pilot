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

const usage = "用法: ocpilot {server|agent|admin reset-password} [-config /path/to/config.json] | hook disconnect | privileged {collect|execute} | doctor {server|agent}"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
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
	if len(args) == 0 {
		return errors.New(usage)
	}
	role := args[0]
	diagnose := role == "doctor"
	if diagnose {
		if len(args) != 2 || args[1] != "agent" && args[1] != "server" {
			return errors.New(usage)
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
		if len(args) < 2 || args[1] != "reset-password" {
			return errors.New(usage)
		}
		if os.Geteuid() == 0 {
			return errors.New("请以中心服务账户运行")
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
	case "privileged":
		if len(args) == 2 && args[1] == "execute" {
			return ocserv.Execute()
		}
		if len(args) != 2 || args[1] != "collect" {
			return errors.New(usage)
		}
		return ocserv.Collect()
	case "server":
		open = server.OpenDB
	case "agent":
		open = agent.OpenDB
	case "-h", "--help":
		fmt.Println(usage)
		return nil
	default:
		return errors.New(usage)
	}

	flags := flag.NewFlagSet(role, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("config", "/etc/ocservpilot/"+role+".json", "配置文件")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return errors.New(usage)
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
	db, err := open(cfg.Database)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if reset {
		return errors.Join(server.ResetPassword(ctx, db), db.Close())
	}
	if role == "server" {
		return errors.Join(server.Run(ctx, db, cfg.Database, cfg.Listen), db.Close())
	}
	return errors.Join(agent.Run(ctx, db, cfg.Config), db.Close())
}
