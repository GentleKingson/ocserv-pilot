package main

import (
	"bytes"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GentleKingson/ocserv-pilot/agent"
	"github.com/GentleKingson/ocserv-pilot/server"

	"github.com/google/uuid"
)

func TestRoleStartup(t *testing.T) {
	for role, open := range map[string]func(string) (*sql.DB, error){"server": server.OpenDB, "agent": agent.OpenDB} {
		t.Run(role, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "db #1%?_pragma=foreign_keys(OFF)")
			config := filepath.Join(dir, role+".json")
			if err := os.WriteFile(config, fmt.Appendf(nil, `{"database":%q}`, path), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := run(ctx, []string{role, "-config", config}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
			var epoch string
			for range 2 {
				db, err := open(path)
				if err != nil {
					t.Fatal(err)
				}
				if db.Stats().MaxOpenConnections != 1 {
					t.Fatal("expected one writer")
				}
				db.SetMaxIdleConns(0) // 每次查询都借用新的物理连接。
				for key, want := range map[string]string{"busy_timeout": "5000", "journal_mode": "wal", "synchronous": "1", "foreign_keys": "1"} {
					var got string
					if err := db.QueryRow("PRAGMA " + key).Scan(&got); err != nil || got != want {
						t.Fatalf("%s=%q, want %q: %v", key, got, want, err)
					}
				}
				if role == "agent" {
					var got string
					if err := db.QueryRow("SELECT epoch_id FROM meta").Scan(&got); err != nil {
						t.Fatal(err)
					}
					if _, err := uuid.Parse(got); err != nil || epoch != "" && got != epoch {
						t.Fatalf("invalid or changed epoch: %q -> %q", epoch, got)
					}
					epoch = got
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestStartupRejectsWrongRoleAndInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.db")
	db, err := server.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err := agent.OpenDB(path); err == nil {
		db.Close()
		t.Fatal("agent accepted server database")
	}
	config := filepath.Join(dir, "server.json")
	for _, data := range []string{`{"database":"relative"}`, fmt.Sprintf(`{"database":%q,"listen":"0.0.0.0:8081"}`, path), fmt.Sprintf(`{"database":%q} {}`, path), fmt.Sprintf(`{"database":%q,"unknown":1}`, path)} {
		if err := os.WriteFile(config, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if run(t.Context(), []string{"server", "-config", config}) == nil {
			t.Fatal("accepted invalid config")
		}
	}
}

func TestCLI(t *testing.T) {
	if os.Getenv("OCP_TEST_CLI") == "1" {
		os.Args = append([]string{"ocpilot"}, flag.Args()...)
		main()
		os.Exit(0)
	}

	invoke := func(t *testing.T, args string, wantCode int) (string, string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestCLI$", "--"}, strings.Fields(args)...)...)
		cmd.Env = append(os.Environ(), "OCP_TEST_CLI=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			t.Fatal(err)
		}
		if code := cmd.ProcessState.ExitCode(); code != wantCode {
			t.Fatalf("%q: exit %d, want %d, stderr %q", args, code, wantCode, stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	t.Run("menu", func(t *testing.T) {
		menu, stderr := invoke(t, "", 0)
		if stderr != "" || strings.Contains(menu, "hook") || strings.Contains(menu, "privileged") {
			t.Fatalf("stdout %q, stderr %q", menu, stderr)
		}
		for _, part := range []string{"用法: ocpilot", "服务\n  server", "管理\n  admin reset-password", "诊断\n  doctor server", "doctor agent"} {
			if !strings.Contains(menu, part) {
				t.Errorf("missing %q in %q", part, menu)
			}
		}
		for _, arg := range []string{"-h", "--help"} {
			if out, errOut := invoke(t, arg, 0); out != menu || errOut != "" {
				t.Errorf("%s: stdout %q, stderr %q", arg, out, errOut)
			}
		}
	})

	t.Run("help", func(t *testing.T) {
		for args, want := range map[string]string{
			"server -config /missing/config --help": "/etc/ocservpilot/server.json",
			"agent -h":                              "/etc/ocservpilot/agent.json",
			"admin --help":                          "admin reset-password",
			"admin reset-password -h":               "/etc/ocservpilot/server.json",
			"doctor -h":                             "doctor <server|agent>",
			"doctor server --help":                  "doctor server",
			"doctor agent -h":                       "doctor agent",
		} {
			out, errOut := invoke(t, args, 0)
			if errOut != "" || !strings.HasPrefix(out, "用法: ocpilot ") || !strings.Contains(out, want) || strings.Contains(out, "hook") || strings.Contains(out, "privileged") {
				t.Errorf("%s: stdout %q, stderr %q", args, out, errOut)
			}
		}
	})

	t.Run("errors", func(t *testing.T) {
		for _, args := range []string{"unknown", "server -bad", "admin reset-password -config", "doctor agent extra"} {
			if out, errOut := invoke(t, args, 2); out != "" || !strings.HasPrefix(errOut, "参数错误:") {
				t.Errorf("%s: stdout %q, stderr %q", args, out, errOut)
			}
		}
		for args, code := range map[string]int{"hook disconnect extra": 0, "privileged collect extra": 1} {
			if out, errOut := invoke(t, args, code); out != "" || errOut == "" || strings.Contains(errOut, "用法") {
				t.Errorf("%s: stdout %q, stderr %q", args, out, errOut)
			}
		}
		if out, errOut := invoke(t, "server -config /dev/null", 1); out != "" || !strings.Contains(errOut, "配置文件为空") || strings.Contains(errOut, "用法") {
			t.Errorf("stdout %q, stderr %q", out, errOut)
		}
	})
}
