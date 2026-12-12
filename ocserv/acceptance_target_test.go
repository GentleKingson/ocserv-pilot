package ocserv

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 仅在隔离目录中响应固定查询，其他调用全部记入副作用清单。
func TestMain(m *testing.M) {
	if os.Args[0] == "/usr/bin/occtl" {
		args := strings.Join(os.Args[1:], " ")
		if args == "--json show users" {
			fmt.Print(`[{"ID":47,"Username":"A","Device":"tun0","State":"connected","raw_connected_at":123}]`)
			return
		}
		f, err := os.OpenFile("/calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			panic(err)
		}
		if _, err = fmt.Fprintln(f, args); err != nil {
			panic(err)
		}
		return
	}
	os.Exit(m.Run())
}

func TestAcceptanceTarget(t *testing.T) {
	if os.Args[0] == "/probe" {
		now, err := Monotonic()
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			user          string
			start, budget int64
			want          string
		}{{"A", 122, 10, "changed"}, {"B", 123, 10, "changed"}, {"A", 123, -1, "expired"}, {"A", 123, 10, "success"}} {
			req := Execution{Action: Action{Kind: "disconnect", PID: 47, Username: tc.user, ConnectedAt: tc.start}, Deadline: now + tc.budget*int64(time.Second)}
			if got := req.run(t.Context()); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		}
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("chroot requires -exec 'sudo -n'")
	}
	t.Run("Identity", TestExecutionTarget)
	root := t.TempDir()
	if err := os.MkdirAll(root+"/usr/bin", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root+"/dev", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/dev/null", nil, 0600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(root+"/probe", data, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(root+"/probe", root+"/usr/bin/occtl"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/probe", "-test.run=^TestAcceptanceTarget$", "-test.timeout=20s")
	cmd.Dir, cmd.SysProcAttr = "/", &syscall.SysProcAttr{Chroot: root}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("target: %v: %s", err, out)
	}
	if calls, err := os.ReadFile(root + "/calls"); err != nil || string(calls) != "disconnect id 47\n" {
		t.Fatalf("expected exactly one disconnect, got %d bytes: %v", len(calls), err)
	}
}
