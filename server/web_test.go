package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/storage"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func TestAdmin(t *testing.T) {
	previous := releaseVersion
	releaseVersion = "1.2.3"
	t.Cleanup(func() { releaseVersion = previous })
	path := filepath.Join(t.TempDir(), "server.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	n.read, err = storage.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer n.read.Close()
	var c *http.Cookie
	request := func(path string, data url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if data != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(data.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w
	}
	request("/", nil, 303)
	if !strings.Contains(request("/login", nil, 200).Body.String(), "reset-password") {
		t.Fatal("missing setup")
	}
	if err = setPassword(db, []byte("test password")); err != nil {
		t.Fatal(err)
	}
	c = request("/login", nil, 200).Result().Cookies()[0]
	request("/favicon.ico", nil, 404)
	w := request("/login", url.Values{"csrf": {c.Value}, "password": {"test password"}}, 303)
	c = w.Result().Cookies()[1]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
	form := url.Values{"action": {"create"}, "name": {"test node"}}
	request("/nodes", form, 403)
	nodesPage := request("/nodes", nil, 200).Body.String()
	if !strings.Contains(nodesPage, `id="token" data-version="1.2.3"`) {
		t.Fatal("missing installer version")
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(nodesPage)
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	form.Set("csrf", csrf[1])
	token := strings.TrimPrefix(request("/nodes", form, 200).Body.String(), "node_id: 1\ntoken: ")
	if len(token) != 43 {
		t.Fatal("invalid token")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE nodes SET name='uncommitted'"); err != nil {
		t.Fatal(err)
	}
	for path := range titles {
		body := request(path, nil, 200).Body.String()
		if strings.Contains(body, "uncommitted") || strings.Contains(body, token) || !strings.Contains(body, "</html>") {
			t.Fatalf("invalid page %s", path)
		}
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	h := protocol.Heartbeat{Identity: protocol.Identity{NodeID: 1, EpochID: uuid.NewString()}, Ready: true, Version: "test", NodeTime: 1}
	beat := func() protocol.Receipt {
		data, e := json.Marshal(h)
		if e != nil {
			t.Fatal(e)
		}
		data = append(data[:len(data)-1], `, "future":true}`...)
		r := httptest.NewRequest("POST", "/agent/heartbeat", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		var ack protocol.Receipt
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ack) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return ack
	}
	for i, user := range []string{"A", "a", "A"} {
		h.Online = append(h.Online, protocol.OnlineUser{SessionID: uuid.NewString(), User: ocserv.User{PID: 10 + i, Username: user, State: "connected", Device: "tun0", ConnectedAt: 10}})
	}
	h.Bans = json.RawMessage(`[{"IP":"invalid"},{"IP":"2001:0DB8::1"},{"IP":7}]`)
	if !strings.Contains(request("/online", nil, 200).Body.String(), "当前无活跃连接") {
		t.Fatal("missing empty state before first heartbeat")
	}
	beat()
	if body := request("/", nil, 200).Body.String(); strings.Contains(body, "部分节点离线") || !strings.Contains(body, "0 / 3 条连接") {
		t.Fatal("first rate sample reported as a node issue")
	}
	if bans, err := n.Latest(1).bans(); err != nil || len(bans) != 1 || bans[0].IP != "2001:db8::1" {
		t.Fatal(bans, err)
	}
	f := url.Values{"id": {"1"}, "action": {"user"}, "epoch": {h.EpochID}, "session": {h.Online[0].SessionID}, "group": {n.Latest(1).GroupKey("A")}}
	request("/operations", f, 403)
	f.Set("csrf", csrf[1])
	h.Online[0], h.Online[2] = h.Online[2], h.Online[0]
	beat()
	request("/operations", f, 303)
	h.Online = h.Online[:2]
	ack := beat()
	request("/operations", f, 400)
	if len(ack.Commands) != 2 {
		t.Fatal(ack)
	}
	for _, cmd := range ack.Commands {
		if cmd.Identity != h.Identity || cmd.Action.Username != "A" || cmd.TTL < 1 || cmd.TTL > 59 {
			t.Fatal(cmd)
		}
		h.Results = append(h.Results, protocol.Result{ID: cmd.ID, Code: "changed"})
	}
	for range 2 {
		if got := beat(); len(got.Commands) != 0 || len(got.Confirmed) != 2 {
			t.Fatal(got)
		}
	}
	if strings.Count(request("/operations", nil, 200).Body.String(), "已跳过</span><br><small>目标连接已变化</small>") != 2 {
		t.Fatal("missing per-target results")
	}
	if err = setPassword(db, []byte("new password")); err != nil {
		t.Fatal(err)
	}
	request("/nodes", form, 303)
}

func TestDashboardHistory(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := page{Now: time.Date(2026, 2, 1, 1, 5, 0, 0, time.UTC)}
	_, err = db.Exec(`INSERT INTO nodes(id,name) VALUES(1,'node');
 INSERT INTO node_epochs VALUES(1,'old','retired'),(1,'new','current');
 INSERT INTO traffic_hourly VALUES
 (1,'old','A',unixepoch('2026-01-31 23:00'),4,1,1),
 (1,'old','A',unixepoch('2026-02-01 00:00'),3,6,1),
 (1,'new','A',unixepoch('2026-02-01 00:00'),11,8,1),
 (1,'new','a',unixepoch('2026-02-01 00:00'),2,7,1),
 (1,'new','A',unixepoch('2026-02-01 01:00'),0,0,1)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.overview(db); err != nil {
		t.Fatal(err)
	}
	if p.Today.Up != 16 || p.Month.Down != 21 || p.Trend[20] != nil || p.Trend[21].Up != 4 || p.Trend[23].Total() != 0 {
		t.Fatal("wrong hourly series or totals")
	}
	p.Path = "/traffic"
	if err = p.history(db, url.Values{"from": {"2026-01-31T23:00"}, "to": {"2026-02-01T01:00"}, "group": {"month"}, "user": {"A"}}); err != nil {
		t.Fatal(err)
	}
	if total := p.PeriodTotal(); total == nil || total.Up != 18 || total.Down != 15 {
		t.Fatal("wrong filtered totals", total)
	}
	if len(p.Periods) != 2 || p.Periods[0].Up != 14 || len(p.Ranking) != 1 || p.Ranking[0].Down != 15 {
		t.Fatal(p.Periods, p.Ranking)
	}
}
