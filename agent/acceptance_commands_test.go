package agent

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

// chroot 内用本测试二进制记录越过 sudo 边界的次数。
func TestMain(m *testing.M) {
	if os.Args[0] == "/usr/bin/sudo" {
		if len(os.Args) != 5 || os.Args[1] != "-n" || os.Args[2] != "/usr/bin/ocpilot-agent" ||
			os.Args[3] != "privileged" || os.Args[4] != "execute" {
			os.Exit(1)
		}
		f, err := os.OpenFile("/calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			panic(err)
		}
		if _, err = f.WriteString("execute\n"); err != nil {
			panic(err)
		}
		if _, err = os.Stat("/interrupt"); err == nil {
			conn, err := net.Dial("unix", "/interrupt")
			if err != nil {
				panic(err)
			}
			// 等待执行进程退出，确保它没有机会收到成功结果。
			if _, err := io.Copy(io.Discard, conn); err != nil {
				panic(err)
			}
			return
		}
		fmt.Print("success")
		return
	}
	os.Exit(m.Run())
}

func TestAcceptanceCommands(t *testing.T) {
	if os.Args[0] == "/probe" {
		acceptanceReplay(t)
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("chroot requires -exec 'sudo -n'")
	}
	root := t.TempDir()
	for _, dir := range []string{"usr/bin", "dev", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(root+"/probe", data, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(root+"/probe", root+"/usr/bin/sudo"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(root+"/dev/null", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{42, 0} {
		cmd := exec.CommandContext(t.Context(), "/probe", "-test.run=^TestAcceptanceCommands$", "-test.timeout=20s")
		cmd.Dir, cmd.SysProcAttr = "/", &syscall.SysProcAttr{Chroot: root}
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
			t.Fatalf("expected exit %d: %v: %s", code, err, out)
		}
		if calls, err := os.ReadFile(root + "/calls"); err != nil || string(calls) != "execute\nexecute\n" {
			t.Fatalf("expected one success and one interrupted execution, got %d bytes: %v", len(calls), err)
		}
	}
	t.Run("Recovery", TestCommandRecovery)
	center, c, nodes := setupSync(t)
	start := time.Unix(1000, 0)
	for _, offset := range []int64{-32, 31, 32} {
		clock := estimateClock(start, start.Add(2*time.Second), 1001-offset)
		h := protocol.Heartbeat{Identity: c.id, NodeTime: 1000, Version: "test", Clock: clock}
		if _, err := c.post(t.Context(), "/agent/heartbeat", h); err != nil {
			t.Fatal(err)
		}
		got := nodes.Latest(c.id.NodeID).Clock
		if got.Offset != float64(offset) || got.RTT != 2 || got.Warning() != (offset != 31) {
			t.Fatalf("clock offset %d: %+v", offset, got)
		}
		checkRows(t, center, fmt.Sprintf("nodes WHERE clock_offset_seconds=%d AND clock_rtt_seconds=2", offset), 1)
	}
}

func acceptanceReplay(t *testing.T) {
	l := openLedger(t, "/agent.db", 1)
	c := reporter{db: l.db, id: protocol.Identity{NodeID: 1}}
	if err := c.db.QueryRow(`SELECT epoch_id FROM meta`).Scan(&c.id.EpochID); err != nil {
		t.Fatal(err)
	}
	cmd := protocol.Command{Identity: c.id, Action: ocserv.Action{Kind: "reload"}, TTL: 5, ID: uuid.NewString()}
	if _, err := os.Stat("/interrupt"); err == nil {
		checkRows(t, l, "commands WHERE result IS NULL", 1)
		if err := c.db.QueryRow(`SELECT id FROM commands WHERE result IS NULL`).Scan(&cmd.ID); err != nil {
			t.Fatal(err)
		}
		if err := c.recoverCommands(); err != nil {
			t.Fatal(err)
		}
		if err := c.execute(t.Context(), time.Now(), cmd); err != nil {
			t.Fatal(err)
		}
		checkRows(t, l, "commands WHERE result='unknown' AND confirmed=0", 1)
		return
	}
	if err := c.execute(t.Context(), time.Now().Add(-6*time.Second), cmd); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "commands WHERE result='expired'", 1)
	if _, err := os.Stat("/calls"); !os.IsNotExist(err) {
		t.Fatal("late response reached sudo")
	}
	cmd.ID = uuid.NewString()
	for range 2 {
		if err := c.execute(t.Context(), time.Now(), cmd); err != nil {
			t.Fatal(err)
		}
	}
	checkRows(t, l, "commands WHERE result='success'", 1)
	// 第二个副作用已发生，结果未回传时直接退出，不执行数据库清理。
	listener, err := net.Listen("unix", "/interrupt")
	if err != nil {
		t.Fatal(err)
	}
	cmd.ID = uuid.NewString()
	go func() {
		if _, err := listener.Accept(); err == nil {
			os.Exit(42)
		}
	}()
	t.Fatalf("expected interrupted execution: %v", c.execute(t.Context(), time.Now(), cmd))
}
