package main

import (
	"bytes"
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

const usage = "用法: ocservpilot {server|agent} [-config /path/to/config.json] | hook disconnect | privileged collect"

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
	data, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	var cfg struct {
		Database string `json:"database"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !filepath.IsAbs(cfg.Database) {
		return errors.New("配置无效：要求单个 JSON 对象，database 必须为绝对路径")
	}
	db, err := open(cfg.Database)
	if err != nil {
		return err
	}
	if role == "agent" {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return errors.Join(agent.Run(ctx, db), db.Close())
	}
	if err := db.Close(); err != nil {
		return err
	}
	slog.Info("数据库初始化完成，M1 仅执行迁移后退出", "role", role)
	return nil
}
