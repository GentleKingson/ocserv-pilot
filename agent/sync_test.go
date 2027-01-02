package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"github.com/GentleKingson/ocserv-pilot/server"

	"github.com/google/uuid"
)

func TestHeartbeatDetailsOmitted(t *testing.T) {
	const count = 3000
	d := &ocserv.ConnectionDetail{UserAgent: strings.Repeat("&", 256)} // JSON 转义后才超限。
	h := protocol.Heartbeat{Online: make([]protocol.OnlineUser, count)}
	for i := range h.Online {
		h.Online[i].PID, h.Online[i].Detail = i+1, d
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got protocol.Heartbeat
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, protocol.MaxHeartbeatBytes)).Decode(&got); err != nil {
			t.Error(err)
			return
		}
		if !got.DetailsOmitted || got.Partial || len(got.Online) != count {
			t.Error("省略标志或基础会话数量异常")
			return
		}
		for i, u := range got.Online {
			if u.PID != i+1 || u.Detail != nil {
				t.Errorf("会话 %d 异常", i)
				return
			}
		}
		json.NewEncoder(w).Encode(protocol.Receipt{ServerTime: 1})
	}))
	defer ts.Close()
	c := reporter{server: ts.URL, http: *ts.Client()}
	if _, err := c.post(t.Context(), "/agent/heartbeat", h); err != nil || h.Online[0].Detail != d {
		t.Fatal("心跳失败或改写了采样快照", err)
	}
}

func setupSync(t *testing.T) (*ledger, *reporter, *server.Nodes) {
	dir := t.TempDir()
	db, err := server.OpenDB(filepath.Join(dir, "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	nodes := server.NewNodes(db)
	id, token, err := nodes.Create("test")
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(token))
	var ok bool
	if err = db.QueryRow(`SELECT token_hash=? FROM nodes WHERE id=?`, hash[:], id).Scan(&ok); err != nil || !ok {
		t.Fatal("token hash", err)
	}
	ts := httptest.NewTLSServer(nodes)
	t.Cleanup(ts.Close)
	l := openLedger(t, filepath.Join(dir, "agent.db"), time.Now().Unix()-10*86400)
	c, err := newReporter(l.db, &Config{Server: ts.URL, NodeID: id, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = ts.Client().Transport
	return &ledger{db: db}, c, nodes
}

func TestReporterPort(t *testing.T) {
	_, c, _ := setupSync(t)
	for host, valid := range map[string]bool{
		"host": true, "host:1": true, "[::1]": true, "[::1]:65535": true,
		"host:": false, "[::1]:": false, "host:0": false, "host:0443": false, "host:65536": false,
	} {
		cfg := Config{Server: "https://" + host, NodeID: c.id.NodeID, Token: c.token}
		_, err := newReporter(c.db, &cfg)
		if (err == nil) != valid {
			t.Errorf("%s: valid=%v, err=%v", host, valid, err)
		}
	}
}

func TestSyncHistoryOnStart(t *testing.T) {
	center, c, _ := setupSync(t)
	now := time.Now().Unix()
	if _, err := c.post(t.Context(), "/agent/heartbeat", protocol.Heartbeat{Identity: c.id, NodeTime: now, Version: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.Exec("INSERT INTO traffic_hourly VALUES ('A', ?, 100, 7, 1, 0)", now-now%3600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	ticks := make(chan time.Time, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.history(ctx, ticks)
	}()
	defer func() { cancel(); <-done }()
	waitFor := func(query string) {
		t.Helper()
		for {
			var ready bool
			if err := c.db.QueryRowContext(ctx, query).Scan(&ready); err != nil {
				t.Fatal(err)
			}
			if ready {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitFor("SELECT acked_revision=1 FROM traffic_hourly")
	checkRows(t, center, "traffic_hourly WHERE upload_bytes=100 AND download_bytes=7 AND revision=1", 1)

	// 新提交的断线审计留在本地，下一轮定时同步后才清理。
	l, err := startLedger(c.db, now, false)
	if err != nil {
		t.Fatal(err)
	}
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 7, Username: "A", Device: "tun0", OccurredAt: now, Duration: new(int64(2)), Upload: 12, Download: 8}
	if err := l.settle(e); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "session_audits", 1)
	checkRows(t, center, "session_audits", 0)
	ticks <- time.Now()
	waitFor("SELECT NOT EXISTS(SELECT 1 FROM session_audits)")
	checkRows(t, center, "session_audits WHERE json_extract(detail,'$.Reason')='short' AND username='A'", 1)
}

func TestSyncHistoryRetryAfter(t *testing.T) {
	_, c, _ := setupSync(t)
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := c.db.Exec("INSERT INTO traffic_hourly VALUES ('A', ?, 100, 7, 1, 0)", now.Truncate(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticks := make(chan time.Time, 2)
	ticks <- now.Add(time.Minute)
	ticks <- now.Add(2 * time.Minute)
	deadline := now.Add(2 * time.Minute)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(ticks) != 2 {
			if len(ticks) != 0 {
				t.Error("retried before Retry-After")
			}
			cancel()
		}
		w.Header().Set("Retry-After", deadline.Format(http.TimeFormat))
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts.Close()
	c.server, c.http.Transport = ts.URL, ts.Client().Transport
	c.history(ctx, ticks)
	if ctx.Err() != context.Canceled {
		t.Fatal("did not retry at Retry-After deadline")
	}
	checkRows(t, &ledger{db: c.db}, "traffic_hourly WHERE acked_revision=0", 1)
}

func TestSyncHistory(t *testing.T) {
	center, c, _ := setupSync(t)
	ctx := t.Context()
	now := time.Now().Unix()
	at := now - now%3600 - 8*86400 + 20
	l, err := startLedger(c.db, now, false)
	if err != nil {
		t.Fatal(err)
	}
	s := Sample{User: ocserv.User{PID: 3, Username: "A", Device: "tun0", ConnectedAt: at - 10}, IfIndex: 2, Upload: 100, Download: 7}
	if err = l.sample(time.Unix(at, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []int64{10, 20, 70} {
		if err = l.sample(time.Unix(at+d, 0), nil); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := c.server
	offline := httptest.NewTLSServer(nil)
	offline.Close()
	c.server = offline.URL
	if err = c.syncHistory(ctx); err == nil {
		t.Fatal("offline sync succeeded")
	}
	if _, ok := err.(retryHistory); ok {
		t.Fatalf("offline sync unexpectedly set Retry-After: %v", err)
	}
	c.server = endpoint
	checkRows(t, l, "traffic_hourly WHERE acked_revision=0", 1)
	if _, err = c.post(ctx, "/agent/heartbeat", protocol.Heartbeat{Identity: c.id, NodeTime: now, Version: "test"}); err != nil {
		t.Fatal(err)
	}
	old, err := c.pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.Hours) != 1 || len(old.Audits) != 1 || c.db.Stats().InUse != 0 {
		t.Fatal("pending must read both batches and release the single connection")
	}
	// 丢弃第一次回执，再次投递。回执落库前收到迟到断线。
	if _, err = c.post(ctx, "/agent/history", old); err != nil {
		t.Fatal(err)
	}
	var path string
	if err = c.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err = c.db.Close(); err != nil {
		t.Fatal(err)
	}
	l = openLedger(t, path, now)
	c.db = l.db
	old, err = c.pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ack, err := c.post(ctx, "/agent/history", old)
	if err != nil {
		t.Fatal(err)
	}
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 3, Username: "A", Device: "tun0", OccurredAt: at + 5, Duration: new(int64(15)), Upload: 99, Download: 13}
	if err = l.settle(e); err != nil {
		t.Fatal(err)
	}
	if err = c.confirm(ctx, old, ack); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "traffic_hourly WHERE revision=2 AND acked_revision=1", 1)
	checkRows(t, l, "session_audits WHERE revision=2", 1)
	if err = c.syncHistory(ctx); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "traffic_hourly WHERE acked_revision=2", 1)
	checkRows(t, l, "session_audits", 0)
	checkRows(t, l, "sessions WHERE counted_up=100", 1)
	ack, err = c.post(ctx, "/agent/history", old)
	if err != nil || len(ack.Hours)+len(ack.Audits) != 0 {
		t.Fatal("stale ack", err)
	}
	h := old.Hours[0]
	for _, rev := range []int64{2, 3} {
		h.Revision, h.Upload, h.Download = rev, 101, 12
		other := h
		other.Username = "B"
		if _, err = c.post(ctx, "/agent/history", protocol.Batch{Identity: c.id, Hours: []protocol.Hour{other, h}}); err == nil {
			t.Fatal("accepted conflicting batch")
		}
	}
	checkRows(t, center, "traffic_hourly", 1)
	checkRows(t, center, "traffic_hourly WHERE revision=2 AND upload_bytes=100 AND download_bytes=13", 1)
	checkRows(t, center, `session_audits WHERE revision=2 AND json_extract(detail,'$.DiffUp')=-1`, 1)
	expired := old.Audits[0]
	expired.SessionID, expired.EndedAt = uuid.NewString(), now-31*86400
	ack, err = c.post(ctx, "/agent/history", protocol.Batch{Identity: c.id, Audits: []protocol.Audit{expired}})
	if err != nil || len(ack.Audits) != 1 || ack.Audits[0] != expired.AuditKey {
		t.Fatal("expired audit not acknowledged", err)
	}
	checkRows(t, center, "session_audits", 1)
}

func TestSyncEpoch(t *testing.T) {
	center, c, n := setupSync(t)
	ctx := t.Context()
	h := protocol.Heartbeat{Version: "test", NodeTime: time.Now().Unix(), Clock: &protocol.Clock{Offset: -32, RTT: 2},
		Online: []protocol.OnlineUser{{SessionID: uuid.NewString(), User: ocserv.User{PID: 1, Username: "a", ConnectedAt: 1, Device: "tun0", State: "connected"}}}}
	beat := func(want bool) {
		t.Helper()
		h.Identity = c.id
		_, err := c.post(ctx, "/agent/heartbeat", h)
		if (err == nil) != want {
			t.Fatalf("heartbeat want %v: %v", want, err)
		}
	}
	beat(true)
	h.Online[0].CountedUp = new(int64(0))
	beat(false)
	h.Online[0].CountedDown = new(int64(-1))
	beat(false)
	h.Online[0].CountedDown = new(int64(1025))
	beat(true)
	if u := n.Latest(c.id.NodeID).Online[0]; u.CountedUp == nil || u.CountedDown == nil || *u.CountedUp != 0 || *u.CountedDown != 1025 {
		t.Fatal("session totals lost in heartbeat")
	}
	h.Online = nil
	beat(true)
	s := n.Latest(c.id.NodeID)
	if !s.CollectionFailed || len(s.Online) != 1 || !s.Clock.Warning() || !s.Offline(s.Received.Add(30*time.Second)) {
		t.Fatal("snapshot status")
	}
	token, err := n.Rotate(c.id.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	beat(false)
	c.token = token
	beat(true)
	old := c.id
	b := protocol.Batch{Identity: old, Hours: []protocol.Hour{{HourKey: protocol.HourKey{Username: "a", Revision: 1}, Upload: 5}}}
	if _, err = c.post(ctx, "/agent/history", b); err != nil {
		t.Fatal(err)
	}
	c.id.EpochID = uuid.NewString()
	beat(false)
	if err = n.Confirm(c.id.NodeID, c.id.EpochID); err != nil {
		t.Fatal(err)
	}
	if !n.Latest(c.id.NodeID).Received.IsZero() {
		t.Fatal("previous snapshot retained")
	}
	beat(true)
	b.Identity = c.id
	if _, err = c.post(ctx, "/agent/history", b); err != nil {
		t.Fatal(err)
	}
	current := c.id
	c.id = old
	beat(false)
	b.Identity = old
	b.Hours[0].Revision = 2
	if _, err = c.post(ctx, "/agent/history", b); err == nil {
		t.Fatal("retired epoch accepted")
	}
	checkRows(t, center, "traffic_hourly WHERE revision=1 AND upload_bytes=5", 2)
	if err = n.Revoke(current.NodeID); err != nil {
		t.Fatal(err)
	}
	c.id = current
	beat(false)
}
