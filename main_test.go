package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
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
