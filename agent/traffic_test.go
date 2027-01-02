package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"

	"github.com/google/uuid"
)

func openLedger(t *testing.T, path string, at int64) *ledger {
	t.Helper()
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	l, err := startLedger(db, at, false)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func checkRows(t *testing.T, l *ledger, query string, want int) {
	t.Helper()
	var got int
	if err := l.db.QueryRow("SELECT count(*) FROM " + query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d want %d: %v", query, got, want, err)
	}
}

func TestBootstrapFirstSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l, err := startLedger(db, 100, true)
	if err != nil || !l.waiting {
		t.Fatal("new node should wait", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER blocked BEFORE UPDATE OF waiting_for_ocserv ON meta
 BEGIN SELECT RAISE(ABORT,'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := l.sample(time.Unix(120, 0), nil); err == nil || !l.waiting {
		t.Fatal("failed first sample left waiting mode", err)
	}
	checkRows(t, l, "meta WHERE waiting_for_ocserv=1 AND first_snapshot_at IS NULL", 1)
	if _, err := db.Exec(`DROP TRIGGER blocked`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, 130)
	if !l.waiting || l.since != 100 {
		t.Fatal("restarting lost the pending deployment")
	}
	if err := l.sample(time.Unix(140, 0), nil); err != nil || l.waiting {
		t.Fatal("valid empty snapshot should start monitoring", err)
	}
	checkRows(t, l, "meta WHERE waiting_for_ocserv=0 AND first_snapshot_at=140", 1)
	l, err = startLedger(l.db, 160, true)
	if err != nil || l.waiting {
		t.Fatal("restart must not re-enable bootstrap", err)
	}
}

func TestTrafficFirstSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	l := openLedger(t, path, 100)
	old := Sample{User: ocserv.User{PID: 1, Username: "old", Device: "tun0", ConnectedAt: 100}, IfIndex: 3, Upload: 91, Download: 32}
	if err := l.recordSample(time.Unix(100, 0), nil, false); err != nil {
		t.Fatal(err)
	}
	if err := l.sample(time.Unix(100, 0), []Sample{old}); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "traffic_hourly", 0)
	if err := l.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, 105)
	old.Upload += 7
	fresh := Sample{User: ocserv.User{PID: 2, Username: "new", Device: "tun1", ConnectedAt: 100}, IfIndex: 4, Upload: 560124, Download: 567500}
	if err := l.sample(time.Unix(110, 0), []Sample{old, fresh}); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `traffic_hourly WHERE username='old' AND upload_bytes=7 AND download_bytes=0`, 1)
	checkRows(t, l, `traffic_hourly WHERE username='new' AND upload_bytes=560124 AND download_bytes=567500`, 1)
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 3, Username: "short", Device: "tun2", OccurredAt: 103, Duration: new(int64(3)), Upload: 11, Download: 29}
	if err := l.settle(e); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `traffic_hourly WHERE username='short' AND upload_bytes=11 AND download_bytes=29`, 1)
	e.EventID, e.PID, e.OccurredAt, e.Duration = uuid.NewString(), 4, 100, new(int64(0))
	if err := l.settle(e); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `sessions WHERE pid=4 AND incomplete=1`, 1)
	checkRows(t, l, `traffic_hourly WHERE username='short' AND revision=1`, 1)
}

func TestTrafficSettlement(t *testing.T) {
	l := openLedger(t, filepath.Join(t.TempDir(), "agent.db"), 3500)
	s := Sample{User: ocserv.User{PID: 1, Username: "a", Device: "tun0", ConnectedAt: 3550}, IfIndex: 3, Upload: 100_000_000, Download: 9}
	if err := l.sample(time.Unix(3590, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	s.ReadErr = os.ErrNotExist
	if err := l.sample(time.Unix(3600, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	if u := l.online[0]; u.CountedUp != nil || u.CountedDown != nil {
		t.Fatal("failed read reported byte counts")
	}
	s.ReadErr = nil
	s.Upload += 2_000_000
	if err := l.sample(time.Unix(3610, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	if u := l.online[0]; !u.RateValid || u.UpRate != 100_000 {
		t.Fatalf("rate: %+v", u)
	}
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 1, Username: "a", Device: "tun0", OccurredAt: 3616, Duration: new(int64(65)), Upload: 99_000_000, Download: 25}
	for range 2 {
		if err := l.settle(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.sample(time.Unix(3620, 0), []Sample{s}); err != nil || len(l.online) != 0 {
		t.Fatalf("stale: %v %v", l.online, err)
	}
	checkRows(t, l, `traffic_hourly WHERE hour_start=0 AND upload_bytes=100000000 AND download_bytes=9 AND revision=1`, 1)
	checkRows(t, l, `traffic_hourly WHERE hour_start=3600 AND upload_bytes=2000000 AND download_bytes=16 AND revision=2`, 1)
	checkRows(t, l, `session_audits WHERE diff_up=-3000000 AND diff_down=16 AND mismatch=1`, 1)
	e.EventID, e.PID, e.Duration, e.Upload = uuid.NewString(), 2, new(int64(0)), 7
	if err := l.settle(e); err != nil {
		t.Fatal(err)
	}
	e.EventID, e.PID, e.Duration = uuid.NewString(), 3, nil
	if err := l.settle(e); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `traffic_hourly WHERE hour_start=3600 AND upload_bytes=2000007 AND download_bytes=41 AND revision=3`, 1)
	checkRows(t, l, `session_audits WHERE reason='ambiguous' AND diff_up IS NULL`, 1)
}

func TestTrafficSpoolRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	l := openLedger(t, path, 86380)
	s := Sample{User: ocserv.User{PID: 8, Username: "b", Device: "tun1", ConnectedAt: 86000}, IfIndex: 7, Upload: 100, Download: 50}
	if err := l.sample(time.Unix(86390, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	id := l.online[0].SessionID
	s.Upload, s.Download = 110, 70
	if err := l.sample(time.Unix(86401, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	if u := l.online[0]; u.CountedUp == nil || u.CountedDown == nil || *u.CountedUp != 10 || *u.CountedDown != 20 {
		t.Fatalf("wrong session totals after baseline: %+v", u)
	}
	for _, at := range []int64{86410, 86420, 86469, 86470} {
		checkRows(t, l, "session_audits", 0)
		if err := l.sample(time.Unix(at, 0), nil); err != nil {
			t.Fatal(err)
		}
	}
	checkRows(t, l, `session_audits WHERE reason='missing' AND revision=1`, 1)
	if _, err := l.db.Exec(`UPDATE traffic_hourly SET acked_revision=revision; DELETE FROM session_audits`); err != nil {
		t.Fatal(err)
	}
	if err := l.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, 86400*10)
	dir := t.TempDir()
	if err := l.cleanupSessions(dir); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `sessions WHERE ended_at IS NOT NULL AND event_id IS NULL`, 1)
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 8, Username: "b", Device: "tun1", OccurredAt: 86405, Duration: new(int64(405)), Upload: 130, Download: 69}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, e.EventID+".json")
	owner := uint32(os.Getuid())
	if err = os.WriteFile(file, data, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err = l.db.Exec(`CREATE TRIGGER fail BEFORE INSERT ON session_audits BEGIN SELECT RAISE(ABORT,'fail'); END`); err != nil {
		t.Fatal(err)
	}
	if err := l.drain(dir, owner); err == nil {
		t.Fatalf("expected rollback: %v", err)
	}
	checkRows(t, l, `session_audits`, 0)
	if _, err = os.Stat(file); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `traffic_hourly WHERE upload_bytes=10 AND download_bytes=20 AND revision=1`, 1)
	if _, err = l.db.Exec(`DROP TRIGGER fail`); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(file, filepath.Join(dir, "!bad.json")); err != nil {
		t.Fatal(err)
	}
	if err := l.drain(dir, owner); err == nil {
		t.Fatalf("expected symlink error: %v", err)
	}
	checkRows(t, l, `session_audits`, 1)
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("bad file blocked valid event")
	}
	if err = l.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, 86400*11)
	if err = os.WriteFile(file, data, 0640); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "!bad.json.bad")); err != nil || target != file {
		t.Fatalf("隔离符号链接: %q, %v", target, err)
	}
	if err := l.drain(dir, owner); err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	checkRows(t, l, `session_audits`, 1)
	checkRows(t, l, `traffic_hourly`, 1)
	checkRows(t, l, `traffic_hourly WHERE hour_start=86400 AND upload_bytes=30 AND download_bytes=20 AND revision=2 AND acked_revision=1`, 1)
	var got string
	if err = l.db.QueryRow(`SELECT session_id FROM session_audits WHERE reason='late' AND revision=2 AND diff_down=-1 AND mismatch=0`).Scan(&got); err != nil || got != id {
		t.Fatalf("late audit %q: %v", got, err)
	}
	if err = l.cleanupSessions(dir); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `sessions`, 1)
}

func TestTrafficSessionCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	dir := t.TempDir()
	l := openLedger(t, path, 100)
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 2, Username: "a", Device: "tun0", OccurredAt: 120, Duration: new(int64(2)), Upload: 7, Download: 11}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, e.EventID+".json"), data, 0640); err != nil {
		t.Fatal(err)
	}
	// 审计已确认，进程在删除 Spool 文件前退出。
	if err = l.settle(e); err != nil {
		t.Fatal(err)
	}
	if _, err = l.db.Exec(`DELETE FROM session_audits`); err != nil {
		t.Fatal(err)
	}
	if err = l.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, 86400)
	if err = l.cleanupSessions(dir); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `sessions`, 1)
	if err = l.drain(dir, uint32(os.Getuid())); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"broken.json", "abandoned.tmp"} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte("{"), 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.drain(dir, uint32(os.Getuid())); err == nil {
		t.Fatal("未报告损坏事件")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "broken.json.bad")); err != nil || string(data) != "{" {
		t.Fatalf("隔离文件: %q, %v", data, err)
	}
	if err = l.drain(dir, uint32(os.Getuid())); err != nil {
		t.Fatal(err)
	}
	// 同名隔离文件未清理前不能覆盖，清理后下一轮继续隔离。
	broken := filepath.Join(dir, "broken.json")
	if err = os.WriteFile(broken, []byte("["), 0640); err != nil {
		t.Fatal(err)
	}
	if err = l.drain(dir, uint32(os.Getuid())); err == nil {
		t.Fatal("未报告隔离冲突")
	}
	if data, err := os.ReadFile(broken + ".bad"); err != nil || string(data) != "{" {
		t.Fatalf("原隔离文件被覆盖: %q, %v", data, err)
	}
	if err = os.Remove(broken + ".bad"); err != nil {
		t.Fatal(err)
	}
	if err = l.drain(dir, uint32(os.Getuid())); err == nil {
		t.Fatal("未重试隔离")
	}
	if data, err := os.ReadFile(broken + ".bad"); err != nil || string(data) != "[" {
		t.Fatalf("重试隔离失败: %q, %v", data, err)
	}
	s := Sample{User: ocserv.User{PID: 2, Username: "a", Device: "tun0", ConnectedAt: 86390}, IfIndex: 5}
	if err = l.sample(time.Unix(86401, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	if err = l.cleanupSessions(dir); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, `sessions`, 1)
	for _, second := range []int64{86402, 86432, 86472} {
		if err = l.recordSample(time.Unix(second, 0), nil, false); err != nil {
			t.Fatal(err)
		}
	}
	checkRows(t, l, `sessions WHERE started_at=86390 AND ended_at IS NULL AND missing=0`, 1)
	checkRows(t, l, `session_audits`, 0)
	checkRows(t, l, `traffic_hourly WHERE upload_bytes=7 AND download_bytes=11 AND revision=1 AND acked_revision=0`, 1)
}
