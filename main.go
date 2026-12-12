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
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/GentleKingson/ocserv-pilot/agent"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/server"
)

const usage = "用法: ocservpilot {server|agent|admin reset-password} [-config /path/to/config.json] | hook disconnect | privileged {collect|execute} | doctor {server|agent}"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		slog.Error("启动失败", "error", err)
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
			return errors.New("请由本机管理员以 root 运行 doctor，权限和日志静默未验证")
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
		Database string `json:"database"`
		*agent.Config
	}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !filepath.IsAbs(cfg.Database) {
		return errors.New("配置无效：要求单个 JSON 对象，database 必须为绝对路径")
	}
	if role == "server" && cfg.Config != nil {
		return errors.New("中心配置含节点字段")
	}
	if diagnose {
		return serviceChecks(ctx, role, cfg.Database, cfg.Config)
	}
	db, err := open(cfg.Database)
	if err != nil {
		return err
	}
	if reset {
		return errors.Join(server.ResetPassword(db), db.Close())
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if role == "server" {
		return errors.Join(server.Run(ctx, db), db.Close())
	}
	return errors.Join(agent.Run(ctx, db, cfg.Config), db.Close())
}
