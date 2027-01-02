package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/storage"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func TestAgentPreflight(t *testing.T) {
	// 不提供数据库，确保拒绝请求时还没有借用写连接。
	n := NewNodes(nil)
	token, _ := issue()
	for _, path := range []string{"/agent/heartbeat", "/agent/history"} {
		for _, auth := range []string{"", "Basic " + token, "Bearer " + token[:42], "Bearer " + token[:42] + "B", "Bearer " + token + "="} {
			body := strings.NewReader("not JSON")
			r := httptest.NewRequest("POST", path, body)
			r.Header.Set("Authorization", auth)
			w := httptest.NewRecorder()
			n.ServeHTTP(w, r)
			if w.Code != 401 || body.Len() != int(body.Size()) {
				t.Fatalf("%s: status %d, unread %d", path, w.Code, body.Len())
			}
		}
	}
	id := protocol.Identity{EpochID: uuid.NewString()}
	h := protocol.Heartbeat{Identity: id, Version: "test", NodeTime: 1}
	b := protocol.Batch{Identity: id}
	check := func(path string, value any) {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", path, bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("%s: status %d", path, w.Code)
		}
	}
	check("/agent/heartbeat", h)
	b.NodeID = -1
	check("/agent/history", b)
	h.NodeID, b.NodeID = 1, 1
	h.Status = json.RawMessage(`[]`)
	check("/agent/heartbeat", h)
	h.Status, h.Results = nil, []protocol.Result{{ID: uuid.NewString(), Code: "invalid"}}
	check("/agent/heartbeat", h)
	b.Hours = []protocol.Hour{{HourKey: protocol.HourKey{Username: "A", Revision: 1, HourStart: 1}}}
	check("/agent/history", b)
	b.Hours, b.Audits = nil, []protocol.Audit{{}}
	check("/agent/history", b)
}

func TestLoginDuringPasswordReset(t *testing.T) {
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
	if err = setPassword(db, []byte("old")); err != nil {
		t.Fatal(err)
	}
	// 模拟 CLI 在独立连接改密：先让登录通过旧密码验证，阻塞在会话写入前。
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := httptest.NewRequest("POST", "/login", strings.NewReader("csrf=test&password=old"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "__Host-login", Value: "test"})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); n.ServeHTTP(w, r) }()
	deadline := time.Now().Add(5 * time.Second)
	for db.Stats().WaitCount == 0 {
		if time.Now().After(deadline) {
			t.Fatal("login did not reach session insert")
		}
		time.Sleep(time.Millisecond)
	}
	reset, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reset.Close()
	if err = setPassword(reset, []byte("new")); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	<-done
	if w.Code != 401 || !strings.Contains(w.Body.String(), "密码不正确，请重试。") || len(w.Result().Cookies()) != 0 {
		t.Fatalf("unexpected login response: %d", w.Code)
	}
}

func TestConsoleBuild(t *testing.T) {
	const revision = "123abcd456789012345678901234567890123456"
	info := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: revision}}}
	if got := consoleBuild("", info); got != (buildInfo{"dev + 123abcd", revision}) {
		t.Fatal(got)
	}
	info.Settings = append(info.Settings, debug.BuildSetting{Key: "vcs.modified", Value: "true"})
	if got := consoleBuild("", info); got != (buildInfo{"dev + 123abcd*", revision}) {
		t.Fatal(got)
	}
	if got := consoleBuild("1.2.3-rc.4", info); got != (buildInfo{Label: "v1.2.3-rc.4"}) {
		t.Fatal(got)
	}
	if got := consoleBuild("", nil); got != (buildInfo{Label: "dev"}) {
		t.Fatal(got)
	}
}

func TestAdmin(t *testing.T) {
	previous, previousURL := releaseVersion, releasesURL
	var lookups atomic.Int32
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		if r.URL.Path == "/limited/latest" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path == "/latest" {
			w.Write([]byte(`{"tag_name":"v1.2.4","immutable":true,"published_at":"2026-12-01T00:00:00Z"}`))
			return
		}
		w.Write([]byte(`[
			{"tag_name":"v1.3.0","published_at":"2026-12-04T00:00:00Z"},
			{"tag_name":"v1.3.0-rc.9","prerelease":true,"published_at":"2026-12-01T00:00:00Z"},
			{"tag_name":"v1.3.0-rc.10","immutable":true,"prerelease":true,"published_at":"2026-12-02T00:00:00Z"},
			{"tag_name":"v1.3.0-rc.11","prerelease":true,"draft":true,"published_at":"2026-12-03T00:00:00Z"}
		]`))
	}))
	defer releases.Close()
	releasesURL = releases.URL
	t.Cleanup(func() { releaseVersion, releasesURL = previous, previousURL })
	releaseVersion = "1.3.0-rc.8"
	if got, err := latestAgentVersion(t.Context()); err != nil || got != "1.3.0-rc.10" {
		t.Fatalf("latest RC: %q, %v", got, err)
	}
	releaseVersion = "1.2.3"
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
	// 过期表单不能创建会话。刷新重定向后的 GET 应能直接取得可用的新表单。
	stale := url.Values{"csrf": {"expired"}, "password": {"test password"}}
	retry := request("/login", stale, 303).Header().Get("Location")
	if retry != "/login?expired=1" {
		t.Fatalf("unexpected login retry location %q", retry)
	}
	login := request(retry, nil, 200)
	c = login.Result().Cookies()[0]
	if c.Name != "__Host-login" || !strings.Contains(login.Body.String(), "Cookie") {
		t.Fatal("missing login cookie or recovery instructions")
	}
	if got := request("/login", stale, 303).Header().Get("Location"); got != retry {
		t.Fatalf("mismatched csrf redirected to %q", got)
	}
	// 另一个标签页打开登录页后，原表单仍能提交。
	firstForm := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(login.Body.String())
	if len(firstForm) != 2 || firstForm[1] != c.Value {
		t.Fatal("login form does not match cookie")
	}
	other := request("/login", nil, 200)
	if !strings.Contains(other.Body.String(), `name="csrf" value="`+c.Value+`"`) {
		t.Fatal("second login page replaced the first form token")
	}
	request("/favicon.ico", nil, 404)
	request("/static/theme.js", nil, 200)
	for _, file := range []string{"theme.js", "common.css", "admin.css", "login.css", "brand/logo-light.svg", "brand/wordmark-dark.svg"} {
		w := httptest.NewRecorder()
		n.ServeHTTP(w, httptest.NewRequest("GET", staticBase+file, nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, max-age=31536000, immutable" {
			t.Fatalf("%s: %d, %s", file, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	checkTheme := func(path, body string) {
		t.Helper()
		script := strings.Index(body, `src="`+staticBase+`theme.js"`)
		if script < 0 || script > strings.Index(body, "<body") || strings.Count(body, `name="theme"`) != 3 {
			t.Fatalf("missing early theme initialization or mode selector: %s", path)
		}
	}
	checkTheme("/login", login.Body.String())
	if strings.Contains(login.Body.String(), staticBase+"admin.css") || !strings.Contains(login.Body.String(), staticBase+"login.css") {
		t.Fatal("login must load its own stylesheet without the console stylesheet")
	}
	for _, name := range []string{"logo-light", "logo-dark", "wordmark-light", "wordmark-dark"} {
		res := request("/static/brand/"+name+".svg", nil, 200)
		if res.Header().Get("Content-Type") != "image/svg+xml" || !bytes.Contains(res.Body.Bytes(), []byte("<svg")) {
			t.Fatalf("invalid brand asset %s", name)
		}
	}
	w := request("/login", url.Values{"csrf": {firstForm[1]}, "password": {"test password"}}, 303)
	c = w.Result().Cookies()[1]
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
	if got := request("/login", stale, 303).Header().Get("Location"); got != "/" {
		t.Fatalf("stale form with existing session redirected to %q", got)
	}
	request("/", nil, 200)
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
	t.Run("ServerUpgrade", func(t *testing.T) {
		previousBuild := buildVersion
		defer func() { buildVersion = previousBuild; n.upgradeBase = "" }()
		buildVersion = "1.2.3"
		const route = "/server-upgrade"
		data := url.Values{"action": {"check"}}
		request(route, data, 403)
		data.Set("csrf", csrf[1])
		request(route, data, 409)
		n.upgradeBase = filepath.Join(t.TempDir(), "upgrade")
		read := func(action string) serverUpdate {
			data.Set("action", action)
			var result serverUpdate
			if err := json.Unmarshal(request(route, data, 200).Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		before := lookups.Load()
		data.Set("rc", "1")
		for range 2 {
			if got := read("notice"); got.Version != "1.2.4" || got.ID != "" {
				t.Fatal(got)
			}
		}
		if lookups.Load() != before+1 {
			t.Fatal("自动检查未共享缓存")
		}
		n.nextCheck = time.Now().Add(-time.Second)
		releasesURL = releases.URL + "/limited"
		if read("notice").Version != "1.2.4" || read("notice").Version != "1.2.4" || lookups.Load() != before+2 {
			t.Fatal("限流时应保留已有提醒并推迟重试")
		}
		releasesURL = releases.URL
		data.Del("rc")
		buildVersion = "1.2.4"
		if got := read("check"); got.State != "current" || got.Version != buildVersion {
			t.Fatal(got)
		}
		data.Set("action", "start")
		data.Set("version", "1.3.0-rc.10")
		request(route, data, 409)
		data.Set("rc", "1")
		if got := read("check"); got.State != "available" || got.Version != "1.3.0-rc.10" {
			t.Fatal(got)
		}
		if got := read("notice"); got.Version != "" {
			t.Fatal("候选版不应触发自动提醒", got)
		}
		listener, err := net.Listen("unix", n.upgradeBase+".sock")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		line := make(chan string, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var id, version string
			if _, err := fmt.Fscanln(conn, &id, &version); err != nil {
				return
			}
			line <- id + " " + version
			fmt.Fprintln(conn, "accepted")
		}()
		task := read("start")
		wire := <-line
		if task.State != "running" || uuid.Validate(task.ID) != nil || wire != task.ID+" 1.3.0-rc.10" {
			t.Fatal(task, wire)
		}
		if err := os.WriteFile(n.upgradeBase+".result", []byte(wire+" success\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if got := read("status"); got.State != "unknown" {
			t.Fatal(got)
		}
		buildVersion = task.Version
		if got := read("status"); got.State != "success" || got.ID != task.ID {
			t.Fatal(got)
		}
	})
	form.Set("csrf", csrf[1])
	created := request("/nodes", form, 200)
	if got := created.Header().Get("X-Agent-Version"); got != "1.2.4" {
		t.Fatalf("latest stable: %q", got)
	}
	token := strings.TrimPrefix(created.Body.String(), "node_id: 1\ntoken: ")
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
		checkTheme(path, body)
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
	if !strings.Contains(request("/online", nil, 200).Body.String(), "当前无活跃连接") {
		t.Fatal("missing empty state before first heartbeat")
	}
	beat()
	if !strings.Contains(request("/nodes", nil, 200).Body.String(), "采集异常") {
		t.Fatal("missing sample without deployment state must still alert")
	}
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 12", Arch: "amd64"}
	beat()
	if body := request("/nodes", nil, 200).Body.String(); !strings.Contains(body, "ocserv 未安装") ||
		strings.Contains(body, `id="count-1"`) || strings.Contains(body, `data-state="异常"`) || strings.Contains(body, "服务状态未更新") {
		t.Fatal("waiting node must be online without a connection count or sampling alarms")
	}
	if body := request("/", nil, 200).Body.String(); !strings.Contains(body, "在线用户</span><b>—") || strings.Contains(body, "部分节点离线") {
		t.Fatal("missing data must not be reported as zero users or a failure")
	}
	if body := request("/online", nil, 200).Body.String(); !strings.Contains(body, "暂无连接数据") || strings.Contains(body, `class="snapshot"`) {
		t.Fatal("waiting node must not appear as an outdated sample")
	}
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 12", Arch: "amd64", PackageVersion: "1.6.1-3~deb12"}
	beat()
	if body := request("/operations", nil, 200).Body.String(); !strings.Contains(body, "ocserv 已安装，未启动") || strings.Contains(body, `id="reload-1"`) {
		t.Fatal("ocserv operations exposed before startup")
	}
	request("/operations", url.Values{"action": {"reload"}, "id": {"1"}, "epoch": {h.EpochID}, "csrf": {csrf[1]}}, 400)
	h.Ocserv = nil
	for i, user := range []string{"A", "a", "A"} {
		h.Online = append(h.Online, protocol.OnlineUser{SessionID: uuid.NewString(), User: ocserv.User{PID: 10 + i, Username: user, State: "connected", Device: "tun0", ConnectedAt: 10}})
	}
	h.Bans = json.RawMessage(`[{"IP":"invalid"},{"IP":"2001:0DB8::1"},{"IP":7},{"IP":"192.0.2.1"}]`)
	h.Status = json.RawMessage(`{"raw_up_since":1,"uptime":0,"Total authentication failures":326,"IPs in ban list":0}`)
	h.Online[0].Detail = &ocserv.ConnectionDetail{UserAgent: "client <script>", DTLS: "AES-256-GCM", LimitTX: "2.0 MB/s"}
	beat()
	firstTick := n.Latest(1).Received.Add(6 * time.Second)
	if err := n.sampleRates(firstTick); err != nil {
		t.Fatal(err)
	}
	if got, err := n.recentRates(firstTick); err != nil || len(got) != 0 {
		t.Fatal("no connection has a rate baseline yet", got, err)
	}
	if body := request("/", nil, 200).Body.String(); strings.Contains(body, "节点运行概况") || strings.Contains(body, "<canvas") || !strings.Contains(body, "等待有效速率采样") {
		t.Fatal("first heartbeat should not produce a zero rate")
	}
	body := request("/nodes", nil, 200).Body.String()
	if !strings.Contains(body, `href="/online?node=1" aria-label="test node #1 的活跃连接：3">3</a>`) {
		t.Fatal("missing per-node connection link")
	}
	statusAt := n.Latest(1).StatusAt
	if statusAt.IsZero() || n.Latest(1).Status != nil {
		t.Fatal("missing status timestamp or retained raw payload")
	}
	if !strings.Contains(body, "326 次") || !strings.Contains(body, "封禁 IP<b>—</b>") || !strings.Contains(body, "0 分 0 秒") {
		t.Fatal("missing service metrics or zero values")
	}
	connections := request("/online", nil, 200).Body.String()
	for _, want := range []string{"client &lt;script&gt;", "AES-256-GCM", "2.0 MB/s", "Agent 未上报扩展信息"} {
		if !strings.Contains(connections, want) {
			t.Fatalf("missing connection detail: %s", want)
		}
	}
	for _, want := range []string{`aria-controls="epoch-1"`, `id="epoch-1" hidden`, `当前数据库 ID <code>` + h.EpochID + `</code>`, `href="/traffic?node=1"`, `href="/audits?node=1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing node detail: %s", want)
		}
	}
	h.Status = nil
	if body := request("/online", nil, 200).Body.String(); strings.Count(body, `data-value="0">00:00:00</td>`) != 3 {
		t.Fatal("negative connection duration or sort key")
	}
	if body := request("/", nil, 200).Body.String(); strings.Contains(body, "部分节点离线") || !strings.Contains(body, "0 / 3 条连接") {
		t.Fatal("first rate sample reported as a node issue")
	}
	if s := n.Latest(1); s.InvalidBans != 2 || len(s.BanList) != 1 || s.BanList[0].IP != "192.0.2.1" {
		t.Fatal(s.BanList, s.InvalidBans)
	}
	if body := request("/operations", nil, 200).Body.String(); !strings.Contains(body, "已跳过 2 条") || !strings.Contains(body, `data-node-name="test node #1"`) {
		t.Fatal("missing partial ban warning or node identity")
	}
	h.Bans = json.RawMessage(`[{"IP":"203.0.113.9","Score":"50"}]`)
	h.Online[0].RateValid, h.Online[0].UpRate, h.Online[0].DownRate = true, 21, 7
	h.Online[1].RateValid, h.Online[1].UpRate, h.Online[1].DownRate = true, 4, 9
	beat()
	if err := n.sampleRates(time.Now()); err != nil {
		t.Fatal(err)
	}
	if body := request("/", nil, 200).Body.String(); !strings.Contains(body, "最近 10 分钟") || !strings.Contains(body, "<canvas") || !strings.Contains(body, "空心点") {
		t.Fatal("missing partially measured rate series")
	}
	if got, err := n.recentRates(time.Now()); err != nil || len(got) != 1 || got[0].Up != 25 || got[0].Down != 16 || !got[0].Partial {
		t.Fatal(got, err)
	}
	if !n.Latest(1).StatusAt.Equal(statusAt) {
		t.Fatal("missing status changed timestamp")
	}
	h.Bans = nil
	beat()
	if body := request("/operations", nil, 200).Body.String(); !strings.Contains(body, "无可用封禁记录") || strings.Contains(body, "暂无封禁 IP") || strings.Contains(body, `value="unban"`) {
		t.Fatal("malformed ban list treated as valid or old target retained")
	}
	h.Bans = json.RawMessage(`[{"IP":"2001:db8::1"},{"IP":"::ffff:192.0.2.1"}]`)
	beat()
	if !strings.Contains(request("/nodes", nil, 200).Body.String(), "封禁 IP<b>0 个</b>") {
		t.Fatal("IPv6-only list should report zero IPv4 bans")
	}
	if body := request("/operations", nil, 200).Body.String(); !strings.Contains(body, "暂无封禁 IP") || strings.Contains(body, "封禁数据异常") {
		t.Fatal("valid empty list did not clear warning")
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
	h.Results, h.Version = nil, "v1.1.12"
	beat()
	releaseVersion = "1.2.3-rc.1"
	upgrade := url.Values{"id": {"1"}, "action": {"upgrade"}, "epoch": {h.EpochID}, "version": {releaseVersion}, "csrf": {csrf[1]}}
	request("/operations", upgrade, 400) // 旧版没有升级入口。
	h.CanUpgrade = true
	beat()
	if !strings.Contains(request("/nodes", nil, 200).Body.String(), "升级至 v1.2.3-rc.1") {
		t.Fatal("missing upgrade action")
	}
	upgrade.Set("version", "1.3.0")
	request("/operations", upgrade, 400)
	upgrade.Set("version", releaseVersion)
	request("/operations", upgrade, 303)
	request("/operations", upgrade, 400)
	h.CanUpgrade = false
	if len(beat().Commands) != 0 {
		t.Fatal("upgrade delivered to legacy agent")
	}
	h.CanUpgrade = true
	upgradeAck := beat()
	if len(upgradeAck.Commands) != 1 || upgradeAck.Commands[0].Upgrade != releaseVersion {
		t.Fatal(upgradeAck)
	}
	h.Results = []protocol.Result{{ID: upgradeAck.Commands[0].ID, Code: "success"}}
	if len(beat().Confirmed) != 0 || !strings.Contains(request("/nodes", nil, 200).Body.String(), "升级中") {
		t.Fatal("upgrade confirmed before target version heartbeat")
	}
	h.Version = "v1.2.3-rc.1"
	if len(beat().Confirmed) != 1 || !strings.Contains(request("/operations", nil, 200).Body.String(), "升级 Agent 至 v1.2.3-rc.1") {
		t.Fatal("upgrade result missing")
	}
	request("/operations", upgrade, 400)
	releaseVersion = "1.2.3"
	if !strings.Contains(request("/nodes", nil, 200).Body.String(), `升级至 v1.2.3"`) {
		t.Fatal("missing stable upgrade after RC")
	}
	h.Results = nil
	h.Bans = json.RawMessage(`[{"IP":"192.0.2.2"},{"IP":"192.0.2.3"},{"IP":"2001:db8::1"}]`)
	beat()
	if !strings.Contains(request("/nodes", nil, 200).Body.String(), "封禁 IP<b>2 个</b>") {
		t.Fatal("node count must follow the IPv4 list, not the status total")
	}
	if _, err := db.Exec(`INSERT INTO commands(id,node_id,epoch_id,action,created_at,expires_at) VALUES(?,1,?,?,unixepoch(),unixepoch()+60)`, uuid.NewString(), h.EpochID, `{"Kind":"unban","IP":"2001:db8::1"}`); err != nil {
		t.Fatal(err)
	}
	unban := url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"unban"}, "csrf": {csrf[1]}, "ip": {"192.0.2.2"}}
	snapshot := func() string {
		body := request("/operations", nil, 200).Body.String()
		match := regexp.MustCompile(`name="snapshot" value="(\d+)"`).FindStringSubmatch(body)
		if match == nil {
			t.Fatal("missing ban snapshot")
		}
		return match[1]
	}
	unban.Set("snapshot", snapshot())
	unban.Set("ip", "2001:db8::1")
	request("/operations", unban, 400)
	unban.Set("ip", "192.0.2.2")
	request("/operations", unban, 303)
	request("/operations", unban, 400)
	h.Bans = nil
	ack = beat()
	if len(ack.Commands) != 1 || ack.Commands[0].Action.IP != "192.0.2.2" {
		t.Fatal(ack.Commands)
	}
	h.Results = []protocol.Result{{ID: ack.Commands[0].ID, Code: "success"}}
	beat()
	request("/operations", unban, 400)
	if body := request("/operations", nil, 200).Body.String(); strings.Contains(body, `id="unban-1-192.0.2.2"`) || !strings.Contains(body, `id="unban-1-192.0.2.3"`) {
		t.Fatal("wrong unban controls after success")
	}
	h.Bans = json.RawMessage(`[{"IP":"192.0.2.2"}]`)
	if len(beat().Confirmed) != 1 {
		t.Fatal("replayed unban not confirmed")
	}
	request("/operations", unban, 400)
	unban.Set("snapshot", snapshot())
	request("/operations", unban, 303)
	rename := url.Values{"action": {"rename"}, "id": {"1"}, "name": {"  香港 & Tokyo  "}}
	request("/nodes", rename, 403)
	rename.Set("csrf", csrf[1])
	if request("/nodes", rename, 200).Body.Len() != 0 {
		t.Fatal("rename must not issue a token")
	}
	rename.Set("id", "999")
	request("/nodes", rename, 400)
	rename.Set("id", "1")
	for _, name := range []string{"  ", strings.Repeat("界", 86)} {
		rename.Set("name", name)
		request("/nodes", rename, 400)
	}
	beat() // 原 Token 和世代仍能上报。
	if body := request("/nodes", nil, 200).Body.String(); !strings.Contains(body, `data-node-name="香港 &amp; Tokyo #1"`) || !strings.Contains(body, `当前数据库 ID <code>`+h.EpochID+`</code>`) {
		t.Fatal("rename lost the node identity or stored the wrong name")
	}
	for _, path := range []string{"/traffic", "/audits"} {
		body := request(path+"?node=999&user=Alice", nil, 400).Body.String()
		if !strings.Contains(body, "无效节点 #999") || !strings.Contains(body, `value="Alice"`) || !strings.Contains(body, "节点不存在") {
			t.Fatal("invalid node filter lost", path)
		}
	}
	rotate := url.Values{"action": {"rotate"}, "id": {"1"}, "csrf": {csrf[1]}}
	if request("/nodes", rotate, 200).Header().Get("X-Agent-Version") != "" {
		t.Fatal("rotation must keep the center version")
	}
	releasesURL = releases.URL + "/limited"
	form.Set("name", "second node")
	fallback := request("/nodes", form, 200)
	if fallback.Header().Get("X-Agent-Version") != "" || !strings.HasPrefix(fallback.Body.String(), "node_id: 2\ntoken: ") {
		t.Fatal("release lookup failure must preserve token issuance and use the center version")
	}
	before := lookups.Load()
	for _, mode := range []string{"yes", "install"} {
		form.Set("bootstrap", mode)
		if res := request("/nodes", form, 200); res.Header().Get("X-Agent-Version") != "" || lookups.Load() != before {
			t.Fatal("new hosts must use the matching installer and Agent version")
		}
	}
	if err = setPassword(db, []byte("new password")); err != nil {
		t.Fatal(err)
	}
	request("/nodes", form, 303)
}

func TestServiceSnapshots(t *testing.T) {
	var s Snapshot
	now := time.Unix(10000, 0)
	sample := func(after, started, failures int64) {
		t.Helper()
		now = now.Add(time.Duration(after) * time.Second)
		s.Received = now.Add(-10 * time.Second)
		status, err := parseService(protocol.Heartbeat{NodeTime: now.Unix(), Status: json.RawMessage(fmt.Sprintf(
			`{"raw_up_since":%d,"uptime":%d,"Total authentication failures":%d}`, started, now.Unix()-started, failures))})
		if err != nil {
			t.Fatal(err)
		}
		s.updateService(now, status)
		s.Received = now
	}
	sample(0, 9000, 326)
	s.updateService(now.Add(10*time.Second), nil)
	s.updateService(now.Add(20*time.Second), &serviceStatus{})
	sample(61, 9000, 329)
	if s.FailureDelta == nil || *s.FailureDelta != 3 || s.Interval != 61 {
		t.Fatal("ordinary heartbeat changed the comparison baseline")
	}
	sample(60, 9000, 1)
	if s.FailureDelta != nil || !s.RestartedAt.IsZero() {
		t.Fatal("counter rollback alone is not a restart")
	}
	sample(60, 10145, 2)
	if s.FailureDelta != nil || !s.RestartedAt.Equal(now) {
		t.Fatal("failed to isolate new service lifetime")
	}
	sample(90, 10200, 4)
	if !s.RestartedAt.IsZero() || s.FailureDelta != nil {
		t.Fatal("compared stale service snapshots")
	}
}

func TestNodeIssues(t *testing.T) {
	p := page{Nodes: []nodeView{
		{State: "已吊销"}, {Authorized: true, State: "等待心跳"}, {Fresh: true},
		{Stale: true}, {Fresh: true, Snapshot: Snapshot{Heartbeat: protocol.Heartbeat{Partial: true}}},
	}}
	if got := p.NodeIssues(); got != 2 {
		t.Fatalf("expected stale and partial nodes only, got %d", got)
	}
}

func TestConnectionDisplay(t *testing.T) {
	p := page{Now: time.Date(2026, 1, 2, 0, 5, 0, 0, time.UTC), Loc: time.FixedZone("UTC+8", 8*3600)}
	p.Nodes = []nodeView{{Fresh: true, Snapshot: Snapshot{Received: p.Now, OnlineAt: p.Now, Heartbeat: protocol.Heartbeat{
		NodeTime: p.Now.Unix(), Online: []protocol.OnlineUser{{
			User:      ocserv.User{PID: 421, ConnectedAt: p.Now.Add(-25*time.Hour - 2*time.Second).Unix()},
			RateValid: true, UpRate: 100, DownRate: 12500,
		}},
	}}}}
	var html bytes.Buffer
	if err := pages.ExecuteTemplate(&html, "online", &p); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PID 421", "08:05:00", "01-01 07:04:58", "25:00:02", "100 B/s", "12.5 KB/s"} {
		if !strings.Contains(html.String(), want) {
			t.Errorf("missing %q in connection view", want)
		}
	}
}

func TestDecimalUnits(t *testing.T) {
	for value, want := range map[float64]string{
		999: "999 B", 1000: "1.00 KB", 1_000_000: "1.00 MB",
		1_073_741_824: "1.07 GB", -1_250_000: "-1.25 MB",
	} {
		if got := units(value); got != want {
			t.Errorf("units(%v) = %q, want %q", value, got, want)
		}
	}
}

func TestOcservInstallCommand(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	id, token, err := n.Create("blank")
	if err != nil {
		t.Fatal(err)
	}
	previous := releaseVersion
	defer func() { releaseVersion = previous }()
	releaseVersion = "1.2.3"
	h := protocol.Heartbeat{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewString()}, NodeTime: 1, Version: "v1.2.2", CanUpgrade: true}
	install := url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"install_ocserv"}, "version": {"1.6.1-3"}}
	upgrade := url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"upgrade"}, "version": {releaseVersion}}
	beat := func(want int) protocol.Receipt {
		t.Helper()
		var ack protocol.Receipt
		if err := n.heartbeat(t.Context(), "Bearer "+token, h, &ack); err != nil || len(ack.Commands) != want {
			t.Fatal(ack, err)
		}
		return ack
	}
	queue := func(form url.Values, want error) {
		t.Helper()
		if err := n.enqueue(form); err != want {
			t.Fatalf("%s: %v, want %v", form.Get("action"), err, want)
		}
	}
	beat(0)
	queue(install, badInput)
	blank := protocol.OcservSetup{Platform: "debian 13", Arch: "amd64", InstallTarget: "1.6.1-3"}
	h.Ocserv = &blank
	beat(0)
	queue(install, nil)
	queue(install, badInput)
	queue(upgrade, badInput)
	beat(0) // 未就绪。
	token, err = n.Rotate(id)
	if err != nil {
		t.Fatal(err)
	}
	queue(install, badInput)
	h.Ready = true
	beat(0) // 旧凭据期间创建的任务已失效。
	queue(upgrade, nil)
	queue(install, badInput)
	h.Results = []protocol.Result{{ID: beat(1).Commands[0].ID, Code: "failed"}}
	beat(0)
	h.Results = nil
	queue(install, nil)
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 13", Arch: "amd64"}
	beat(0)
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 13", Arch: "arm64", InstallTarget: "1.6.1-3"}
	beat(0)
	h.Ocserv = &blank
	cmd := beat(1).Commands[0]
	if cmd.InstallOcserv != "1.6.1-3" || cmd.Upgrade != "" || cmd.Action != (ocserv.Action{}) || cmd.ID != beat(1).Commands[0].ID {
		t.Fatal(cmd)
	}
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 13", Arch: "amd64", RunningID: cmd.ID}
	beat(0)
	queue(upgrade, badInput)
	if _, err := db.Exec(`UPDATE commands SET created_at=unixepoch()-901,expires_at=unixepoch()-841 WHERE id=?`, cmd.ID); err != nil {
		t.Fatal(err)
	}
	h.Ocserv = &protocol.OcservSetup{Platform: "debian 13", Arch: "amd64", State: "installed", PackageVersion: "1.6.1-3~deb13"}
	beat(0) // 仅包版本相符不能证明任务成功。
	var pending bool
	if err := db.QueryRow(`SELECT result IS NULL FROM commands WHERE id=?`, cmd.ID).Scan(&pending); err != nil || !pending {
		t.Fatal(pending, err)
	}
	h.Results = []protocol.Result{{ID: cmd.ID, Code: "success"}}
	for _, mismatch := range []protocol.OcservSetup{
		{Platform: "debian 13", Arch: "amd64", State: "installed", PackageVersion: "1.6.1-3~deb12"},
		{Platform: "debian 13", Arch: "arm64", State: "installed", PackageVersion: "1.6.1-3~deb13"},
	} {
		installed := h.Ocserv
		h.Ocserv = &mismatch
		if len(beat(0).Confirmed) != 0 {
			t.Fatal("accepted inconsistent receipt")
		}
		h.Ocserv = installed
	}
	// 离线期间已手动启动服务。正常采样不能替代包信息，也不应回到待部署。
	h.Ocserv = nil
	h.Online = []protocol.OnlineUser{}
	if len(beat(0).Confirmed) != 0 {
		t.Fatal("accepted success without package evidence")
	}
	h.Results[0].Installed = &protocol.OcservSetup{Platform: "debian 13", Arch: "amd64", PackageVersion: "1.6.1-3~deb13"}
	for range 2 {
		if ids := beat(0).Confirmed; len(ids) != 1 || ids[0] != cmd.ID {
			t.Fatal("lost late receipt", ids)
		}
	}
	if s := n.Latest(id); s.Ocserv != nil || s.Online == nil || s.CollectionFailed {
		t.Fatal("late receipt interrupted sampling")
	}
	var code string
	if err := db.QueryRow(`SELECT result FROM commands WHERE id=?`, cmd.ID).Scan(&code); err != nil || code != "success" {
		t.Fatal(code, err)
	}
	queue(install, badInput)
	h.Results, h.Online, h.Ocserv = nil, nil, &blank
	beat(0)
	queue(install, nil)
	other := h
	other.EpochID = uuid.NewString()
	if err := n.heartbeat(t.Context(), "Bearer "+token, other, &protocol.Receipt{}); err != wrongEpoch {
		t.Fatal(err)
	}
	beat(0) // 出现待确认世代后，停止下发已入队的首装任务。
	if err := n.Confirm(id, other.EpochID); err != nil {
		t.Fatal(err)
	}
	h = other
	beat(0)
	queue(install, badInput) // 旧页面的世代已失效。
	install.Set("epoch", h.EpochID)
	queue(install, nil)
	if err := n.Revoke(id); err != nil {
		t.Fatal(err)
	}
	queue(install, badInput)
	if err := n.heartbeat(t.Context(), "Bearer "+token, h, &protocol.Receipt{}); err != unauthorized {
		t.Fatal(err)
	}
}

func TestOcservFirstStart(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	id, token, err := n.Create("new")
	if err != nil {
		t.Fatal(err)
	}
	h := protocol.Heartbeat{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewString()}, Ready: true, Version: "v1.2.3", NodeTime: 10,
		Ocserv: &protocol.OcservSetup{Platform: "debian 12", Arch: "amd64", PackageVersion: "1.6.1-3~deb12", State: "installed"}}
	beat := func(count int) protocol.Receipt {
		t.Helper()
		var ack protocol.Receipt
		if err := n.heartbeat(t.Context(), "Bearer "+token, h, &ack); err != nil || len(ack.Commands) != count || len(ack.Confirmed) != len(h.Results) {
			t.Fatal(ack, err)
		}
		h.Results = nil
		return ack
	}
	form := url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"preview_ocserv"}, "domain": {"vpn.example.org"}, "certificate": {"edge"}, "port": {"4443"}, "pool": {"10.77.0.0/24"}, "max_clients": {"16"}, "max_same": {"2"}, "dns": {"1.1.1.1 9.9.9.9"}, "mode": {"split"}, "routes": {"192.0.2.0/24"}}
	queue := func(want error) {
		t.Helper()
		if err := n.enqueue(form); err != want {
			t.Fatalf("%s: got %v, want %v", form.Get("action"), err, want)
		}
	}
	beat(0)
	queue(badInput) // 只有首装回执。
	h.First = &protocol.FirstStatus{State: "ready"}
	beat(0)
	form.Set("mode", "full")
	form.Del("routes")
	queue(badInput)
	form.Set("full_confirmed", "yes")
	queue(nil)
	queue(badInput)
	h.First = nil
	beat(0) // 入队后撤销。
	h.First = &protocol.FirstStatus{State: "ready"}
	preview := beat(1).Commands[0]
	if c := preview.Configure; c == nil || c.Config == nil || !c.Config.FullTunnel || c.Config.Port != 4443 || len(c.Config.DNS) != 2 {
		t.Fatal(preview)
	}
	h.Results = []protocol.Result{{ID: preview.ID, Code: "success"}}
	h.First = &protocol.FirstStatus{State: "preview", ID: preview.ID, Config: preview.Configure.Config, Exits: []string{"eth0"}}
	beat(0)
	form = url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"start_ocserv"}, "ref": {preview.ID}}
	queue(badInput)
	form.Set("confirmed", "yes")
	queue(nil)
	saved := h.First
	h.First = &protocol.FirstStatus{State: "ready"}
	beat(0)
	h.First = saved
	start := beat(1).Commands[0]
	if c := start.Configure; c == nil || c.Ref != preview.ID || c.Step != "start" || c.Config != nil {
		t.Fatal(start)
	}
	h.Ocserv = nil
	h.Online = []protocol.OnlineUser{}
	h.Results = []protocol.Result{{ID: start.ID, Code: "success"}}
	h.First = &protocol.FirstStatus{State: "started", ID: start.ID}
	beat(0)
	form.Set("action", "enable_ocserv")
	form.Set("ref", start.ID)
	queue(badInput) // 空快照不能证明双向传输。
	h.First = &protocol.FirstStatus{State: "verified", ID: start.ID}
	beat(0)
	queue(nil)
	form.Set("action", "reload")
	queue(badInput)
	enable := beat(1).Commands[0]
	if c := enable.Configure; c == nil || c.Ref != start.ID || c.Step != "enable" {
		t.Fatal(enable)
	}
	h.Results = []protocol.Result{{ID: enable.ID, Code: "success"}}
	h.First = &protocol.FirstStatus{State: "enabled", ID: enable.ID}
	beat(0)
	queue(nil)
	form.Set("action", "enable_ocserv")
	queue(badInput)
	var p page
	if err := p.operations(db, nil); err != nil || len(p.Commands) != 4 || p.Commands[1].Configure.Step != "enable" || p.Commands[1].Status != "成功" {
		t.Fatal(p.Commands, err)
	}
}

func TestTunerPreview(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	id, token, err := n.Create("edge")
	if err != nil {
		t.Fatal(err)
	}
	h := protocol.Heartbeat{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewString()}, Ready: true,
		Version: "v1.2.3", NodeTime: 10, Online: []protocol.OnlineUser{}}
	beat := func(count int) protocol.Receipt {
		t.Helper()
		var ack protocol.Receipt
		if err := n.heartbeat(t.Context(), "Bearer "+token, h, &ack); err != nil || len(ack.Commands) != count || len(ack.Confirmed) != len(h.Results) {
			t.Fatal(ack, err)
		}
		return ack
	}
	form := url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"install_tuner"}, "version": {protocol.TunerRelease}, "confirmed": {"yes"}}
	queue := func(want error) {
		t.Helper()
		if err := n.enqueue(form); err != want {
			t.Fatalf("%s: got %v, want %v", form.Get("action"), err, want)
		}
	}
	beat(0)
	queue(badInput) // 旧 Agent。
	h.Tuner = &protocol.TunerStatus{Service: true, Present: true}
	beat(0)
	queue(badInput) // 服务权限不能安装。
	form = url.Values{"id": {"1"}, "epoch": {h.EpochID}, "action": {"preview_tuner"}, "version": {protocol.TunerRelease},
		"module": {"ocserv"}, "mode": {"latency"}, "download": {"500"}, "upload": {"100"}, "rtt": {"160"}, "clients": {"20"}}
	queue(badInput) // 恢复文件不全。
	h.Tuner = &protocol.TunerStatus{Service: true, Present: true, RecoveryFiles: true}
	beat(0)
	form.Set("module", "transport")
	queue(badInput)
	form.Set("module", "ocserv")
	queue(nil)
	form.Set("action", "reload")
	queue(badInput)
	saved := h.Tuner
	h.Tuner = nil
	beat(0) // 排队后撤权。
	h.Tuner = saved
	cmd := beat(1).Commands[0]
	if task := cmd.Tuner; task == nil || !task.Valid() || task.Mode != "latency" || task.Download != 500 || task.Upload != 100 || task.RTT != 160 || task.Clients != 20 {
		t.Fatal(cmd)
	}
	h.Ready = false
	h.Tuner = &protocol.TunerStatus{Service: true, Present: true, RecoveryFiles: true, RunningID: cmd.ID}
	beat(0)
	h.Ready, h.Tuner = true, saved
	h.Results = []protocol.Result{{ID: cmd.ID, Code: "success"}}
	if err := n.heartbeat(t.Context(), "Bearer "+token, h, new(protocol.Receipt)); err != invalid {
		t.Fatal("缺少报告仍被确认", err)
	}
	h.Results[0].Report = &protocol.TunerReport{Recovery: true, Digest: strings.Repeat("a", 64), Budget: 8192,
		Items: []protocol.TunerItem{{Key: "dpd", State: "change", Before: "90", Candidate: "30", Risk: "medium", Activation: "reload"}}}
	beat(0)
	h.Results[0].Report.Items[0].Candidate = "60"
	beat(0) // 回执丢失再发，不能覆盖原报告。
	p := page{Path: "/nodes", Now: time.Now()}
	if err := p.loadNodes(n); err != nil || len(p.Nodes) != 1 || p.Nodes[0].Tuning.Report == nil || p.Nodes[0].Tuning.Groups()[0].Items[0].Candidate != "30" {
		t.Fatal(p.Nodes, err)
	}
	p = page{Path: "/nodes", Now: time.Unix(p.Nodes[0].Tuning.Created+300, 0)}
	if err := p.loadNodes(n); err != nil || p.Nodes[0].Tuning.Report != nil || !strings.Contains(p.Nodes[0].Tuning.Status, "过期") {
		t.Fatal(p.Nodes, err)
	}
	queue(nil)
}

func TestWaitingNodeRates(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	for _, name := range []string{"waiting", "active"} {
		id, token, err := n.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		h := protocol.Heartbeat{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewString()}, NodeTime: 1, Version: "test"}
		if name == "waiting" {
			// 先遇到一次探测故障。确认待部署后要移除之前的缺样记录。
			if err := n.heartbeat(t.Context(), "Bearer "+token, h, &protocol.Receipt{}); err != nil {
				t.Fatal(err)
			}
			h.Ocserv = &protocol.OcservSetup{Platform: "ubuntu 24.04", Arch: "arm64"}
			h.Online = []protocol.OnlineUser{}
			if err := n.heartbeat(t.Context(), "Bearer "+token, h, &protocol.Receipt{}); err != invalid {
				t.Fatal("accepted both waiting and a valid snapshot", err)
			}
			h.Online = nil
		} else {
			h.Online = []protocol.OnlineUser{{SessionID: uuid.NewString(), User: ocserv.User{PID: 7, Username: "alice", State: "connected", Device: "tun0", ConnectedAt: 1}, RateValid: true, UpRate: 31, DownRate: 74}}
		}
		if err := n.heartbeat(t.Context(), "Bearer "+token, h, &protocol.Receipt{}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Add(6 * time.Second)
	p := page{Now: now}
	if err := p.loadNodes(n); err != nil || p.Online != 2 || p.Users != 1 || p.Connections != 1 || p.NodeIssues() != 0 || p.WaitingOnly() {
		t.Fatal("mixed node totals", p.Online, p.Users, p.Connections, p.NodeIssues(), err)
	}
	if err := n.sampleRates(now); err != nil {
		t.Fatal(err)
	}
	if got, err := n.recentRates(now); err != nil || len(got) != 1 || got[0].Partial || got[0].Up != 31 || got[0].Down != 74 {
		t.Fatal("waiting node polluted rates", got, err)
	}
}

func TestRateWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	n := NewNodes(db)
	now := time.Unix(1_800_000_000, 0)
	sample := func(at time.Time) {
		t.Helper()
		if err := n.sampleRates(at); err != nil {
			t.Fatal(err)
		}
	}
	// 心跳在采样边界前后到达，第二轮收到两条，第三轮没有新心跳。
	n.pendingRates[1] = rateQueue{newer: rateSample{received: now.Add(-time.Second), valid: true, up: 12}}
	sample(now)
	q := n.pendingRates[1]
	q.older, q.newer = q.newer, rateSample{received: now.Add(9 * time.Second), valid: true, down: 31}
	n.pendingRates[1] = q
	n.pendingRates[2] = rateQueue{newer: rateSample{received: now.Add(2 * time.Second), valid: true, up: 5, down: 7}}
	for i := 1; i <= 3; i++ {
		sample(now.Add(time.Duration(i) * rateInterval))
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n = NewNodes(db)
	got, err := n.recentRates(now.Add(40 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (ratePoint{At: now.Unix() + 10, Up: 17, Down: 7}) || got[1] != (ratePoint{At: now.Unix() + 20, Down: 31, Partial: true}) {
		t.Fatalf("duplicated or lost a sample: %+v", got)
	}
	for i := 5; i <= 64; i++ {
		at := now.Add(time.Duration(i) * rateInterval)
		n.pendingRates[1] = rateQueue{newer: rateSample{received: at.Add(-6 * time.Second), valid: true}}
		sample(at)
	}
	got, err = n.recentRates(now.Add(640 * time.Second))
	if err != nil || len(got) != 60 || got[0].At != now.Unix()+50 || got[59].At != now.Unix()+640 {
		t.Fatal("wrong rolling window", got, err)
	}
	expired := now.Add(1240 * time.Second)
	if got, err := n.recentRates(expired); err != nil || len(got) != 0 {
		t.Fatal("expired samples visible before cleanup", got, err)
	}
	sample(expired)
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM rate_samples`).Scan(&count); err != nil || count != 0 {
		t.Fatal("expired samples retained without heartbeats", count, err)
	}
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
	if p.Today.Up != 16 || p.Month.Down != 21 {
		t.Fatal("wrong overview totals")
	}
	p.Path = "/traffic"
	if err = p.history(db, nil); err != nil || len(p.Periods) != 3 || p.Periods[2].Up != 4 || p.Periods[0].Total() != 0 {
		t.Fatal("wrong hourly series", err, p.Periods)
	}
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

func TestNodeStateAfterRestart(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO nodes(name,token_hash,last_heartbeat) VALUES
 ('new',randomblob(32),NULL),('recent',randomblob(32),99),('old',randomblob(32),70),('revoked',NULL,NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	p := page{Now: time.Unix(100, 0)}
	if err = p.loadNodes(NewNodes(db)); err != nil {
		t.Fatal(err)
	}
	if p.Online != 0 || len(p.Nodes) != 4 {
		t.Fatal(p.Online, len(p.Nodes))
	}
	for i, want := range []string{"待接入", "等待心跳", "离线", "已吊销"} {
		if v := p.Nodes[i]; v.State != want || v.Fresh || !v.Offline(p.Now) {
			t.Fatalf("%s: state %s, fresh %t", v.Name, v.State, v.Fresh)
		}
	}
}

func TestChangePassword(t *testing.T) {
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
	if err := setPassword(db, []byte("old")); err != nil {
		t.Fatal(err)
	}
	request := func(path string, session *http.Cookie, form url.Values, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if form != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
		return w
	}
	login := func(password string, want int) *httptest.ResponseRecorder {
		nonce := request("/login", nil, nil, 200).Result().Cookies()[0]
		return request("/login", nonce, url.Values{"csrf": {nonce.Value}, "password": {password}}, want)
	}
	request("/password", nil, nil, 303)
	first := login("old", 303).Result().Cookies()[1]
	if !strings.Contains(request("/", first, nil, 200).Body.String(), `href="/password"`) {
		t.Fatal("missing administrator link")
	}
	source := "/audits?user=Alice%26Bob&page=2"
	body := request(source, first, nil, 200).Body.String()
	link := regexp.MustCompile(`href="(/password[?][^"]+)"`).FindStringSubmatch(body)
	if len(link) != 2 {
		t.Fatal("missing password link with return target")
	}
	back := `href="/audits?user=Alice%26Bob&amp;page=2" class="password-back"`
	if !strings.Contains(request(link[1], first, nil, 200).Body.String(), back) {
		t.Fatal("password link lost audit filters")
	}
	for _, target := range []string{"", "//example.org", "https://example.org/nodes", "/password"} {
		body := request("/password?returnTo="+url.QueryEscape(target), first, nil, 200).Body.String()
		if !strings.Contains(body, `href="/" class="password-back"`) {
			t.Fatal("invalid return target did not fall back to overview")
		}
	}
	second := login("old", 303).Result().Cookies()[1]
	csrfFor := func(session *http.Cookie) string {
		t.Helper()
		body := request("/password", session, nil, 200).Body.String()
		match := regexp.MustCompile(`action="/password"[^>]*><input type="hidden" name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
		if len(match) != 2 {
			t.Fatal("missing password form or CSRF")
		}
		return match[1]
	}
	form := url.Values{"current": {"old"}, "password": {"new"}, "confirm": {"new"}}
	request("/password", nil, form, 303)
	request("/password", first, form, 403)
	form.Set("csrf", csrfFor(first))
	form.Set("returnTo", source)
	for _, test := range []struct{ current, next, confirm string }{
		{"wrong", "new", "new"}, {"old", "new", "other"}, {"old", "", ""}, {"old", "old", "old"},
		{"old", strings.Repeat("字", 25), strings.Repeat("字", 25)},
	} {
		form.Set("current", test.current)
		form.Set("password", test.next)
		form.Set("confirm", test.confirm)
		if !strings.Contains(request("/password", first, form, 400).Body.String(), back) {
			t.Fatal("validation error lost return target")
		}
	}
	request("/", second, nil, 200)
	next := strings.Repeat("字", 24)
	form.Set("password", next)
	form.Set("confirm", next)
	res := request("/password", first, form, 303)
	if res.Header().Get("Location") != "/login" {
		t.Fatal("missing login redirect")
	}
	if cookies := res.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != "__Host-session" || cookies[0].MaxAge >= 0 {
		t.Fatal("session cookie not cleared")
	}
	request("/", first, nil, 303)
	request("/", second, nil, 303)
	login("old", 401)
	active := login(next, 303).Result().Cookies()[1]
	// 模拟已验证当前密码，但提交写事务之前用户退出登录。
	var hash []byte
	if err := db.QueryRow(`SELECT password_hash FROM admins WHERE id=1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(active.Value))
	request("/logout", active, url.Values{"csrf": {csrfFor(active)}}, 303)
	if err := replacePassword(db, []byte("stale"), hash, digest[:]); err != http.ErrNoCookie {
		t.Fatalf("logged-out password change: %v", err)
	}
	login(next, 303)
}

func TestTimezoneResolutionAndViews(t *testing.T) {
	// Reject Local, path traversal, and invalid names; prefer ?tz= over cookie.
	for _, bad := range []string{"", "Local", "../UTC", "Asia//Shanghai", "Invalid/Zone", strings.Repeat("A", 65)} {
		if _, ok := loadLocation(bad); ok {
			t.Fatalf("accepted invalid timezone %q", bad)
		}
	}
	req := httptest.NewRequest("GET", "/?tz=America/New_York", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-tz", Value: "Asia%2FHong_Kong"})
	if loc, explicit := resolveLocation(req); !explicit || loc.String() != "America/New_York" {
		t.Fatalf("expected explicit America/New_York, got %v %t", loc, explicit)
	}
	req = httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-tz", Value: "Asia%2FHong_Kong"})
	if loc, explicit := resolveLocation(req); explicit || loc.String() != "Asia/Hong_Kong" {
		t.Fatalf("expected cookie Asia/Hong_Kong, got %v %t", loc, explicit)
	}
	req = httptest.NewRequest("GET", "/?tz=Local", nil)
	req.AddCookie(&http.Cookie{Name: "__Host-tz", Value: "Local"})
	if loc, explicit := resolveLocation(req); explicit || loc != time.UTC {
		t.Fatalf("expected UTC fallback for Local, got %v %t", loc, explicit)
	}

	path := filepath.Join(t.TempDir(), "server.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO nodes(id,name) VALUES(1,'edge');
 INSERT INTO node_epochs VALUES(1,'e1','current');
 INSERT INTO traffic_hourly VALUES
 (1,'e1','A',unixepoch('2026-01-31 15:00'),10,20,1),
 (1,'e1','A',unixepoch('2026-01-31 16:00'),30,40,1),
 (1,'e1','A',unixepoch('2026-01-31 18:00'),50,60,1),
 (1,'e1','A',unixepoch('2026-01-31 19:00'),70,80,1),
 (1,'e1','A',unixepoch('2026-11-01 05:00'),100,200,1),
 (1,'e1','A',unixepoch('2026-11-01 06:00'),300,400,1)`)
	if err != nil {
		t.Fatal(err)
	}

	// Asia/Hong_Kong (UTC+8): at 2026-01-31 16:30 UTC (2026-02-01 00:30 +08),
	// 15:00 UTC is Jan 31 23:00 +08, while 16:00 UTC is Feb 1 00:00 +08.
	hk, ok := loadLocation("Asia/Hong_Kong")
	if !ok {
		t.Fatal("failed to load Asia/Hong_Kong")
	}
	p := page{Now: time.Date(2026, 1, 31, 16, 30, 0, 0, time.UTC), Loc: hk}
	if err = p.overview(db); err != nil {
		t.Fatal(err)
	}
	if p.Today == nil || p.Month == nil || p.Today.Up != 30 || p.Today.Down != 40 || p.Month.Up != 30 || p.Month.Down != 40 {
		t.Fatalf("unexpected HK today/month: today=%+v month=%+v", p.Today, p.Month)
	}
	p.Path = "/traffic"
	if err = p.history(db, url.Values{"from": {"2026-01-31T23:00"}, "to": {"2026-02-01T01:00"}, "group": {"month"}}); err != nil {
		t.Fatal(err)
	}
	if len(p.Periods) != 2 || p.Periods[0].Label != "2026-02" || p.Periods[0].Up != 30 || p.Periods[1].Label != "2026-01" || p.Periods[1].Up != 10 {
		t.Fatalf("unexpected HK month buckets: %+v", p.Periods)
	}

	// America/New_York DST fall-back on 2026-11-01: two 01:00 hours remain separate and disambiguated.
	ny, ok := loadLocation("America/New_York")
	if !ok {
		t.Fatal("failed to load America/New_York")
	}
	for hour, want := range map[int]int64{5: 300, 6: 1000} {
		home := page{Now: time.Date(2026, 11, 1, hour, 30, 0, 0, time.UTC), Loc: ny, ExplicitTZ: true}
		if err := home.overview(db); err != nil {
			t.Fatal(err)
		}
		for _, link := range []string{home.TodayURL, home.MonthURL} {
			u, err := url.Parse(link)
			if err != nil {
				t.Fatal(err)
			}
			detail := page{Path: u.Path, Now: home.Now}
			if err := detail.history(db, u.Query()); err != nil || detail.PeriodTotal() == nil || detail.PeriodTotal().Total() != want {
				t.Errorf("%s: got %+v, %v; want %d bytes", link, detail.PeriodTotal(), err, want)
			}
			edited := u.Query()
			edited.Set("to", "2026-11-01T03:00")
			if err := detail.history(db, edited); err != nil || detail.PeriodTotal() == nil || detail.PeriodTotal().Total() != 1000 {
				t.Errorf("manual end time: got %+v, %v; want 1000 bytes", detail.PeriodTotal(), err)
			}
		}
	}
	dst := page{Path: "/traffic", Now: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC), Loc: ny}
	if err = dst.history(db, url.Values{"from": {"2026-11-01T00:00"}, "to": {"2026-11-01T03:00"}, "group": {"hour"}}); err != nil {
		t.Fatal(err)
	}
	if len(dst.Periods) != 2 || dst.Periods[0].Label != "2026-11-01 01:00 UTC-5" || dst.Periods[0].Up != 300 ||
		dst.Periods[1].Label != "2026-11-01 01:00 UTC-4" || dst.Periods[1].Up != 100 {
		t.Fatalf("unexpected DST hourly buckets: %+v", dst.Periods)
	}
	dstDay := page{Path: "/traffic", Now: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC), Loc: ny}
	if err = dstDay.history(db, url.Values{"from": {"2026-11-01T00:00"}, "to": {"2026-11-01T03:00"}, "group": {"day"}}); err != nil {
		t.Fatal(err)
	}
	if len(dstDay.Periods) != 1 || dstDay.Periods[0].Label != "2026-11-01" || dstDay.Periods[0].Up != 400 || dstDay.Periods[0].End-dstDay.Periods[0].Start != 25*3600 {
		t.Fatalf("unexpected DST day bucket: %+v", dstDay.Periods)
	}

	// Asia/Kolkata (UTC+5:30): 18:00 UTC is Jan 31 23:30 IST, 19:00 UTC is Feb 1 00:30 IST.
	ist, ok := loadLocation("Asia/Kolkata")
	if !ok {
		t.Fatal("failed to load Asia/Kolkata")
	}
	in := page{Now: time.Date(2026, 1, 31, 19, 15, 0, 0, time.UTC), Loc: ist}
	if err = in.overview(db); err != nil {
		t.Fatal(err)
	}
	if in.Today == nil || in.Today.Up != 70 || in.Today.Down != 80 {
		t.Fatalf("unexpected IST today: %+v", in.Today)
	}
	in.Path = "/traffic"
	for group, link := range map[string]string{"hour": in.TodayURL, "day": in.MonthURL} {
		u, err := url.Parse(link)
		if err != nil || u.Path != "/traffic" || u.Query().Get("group") != group || u.Query().Get("tz") != "Asia/Kolkata" {
			t.Fatal("invalid overview link", link)
		}
		if err := in.history(db, u.Query()); err != nil || len(in.Periods) != 1 || *in.PeriodTotal() != *in.Today {
			t.Fatal("overview link included the previous day", link, err, in.Periods)
		}
	}
	if err = in.history(db, url.Values{"from": {"2026-01-31T23:30"}, "to": {"2026-02-01T01:30"}, "group": {"hour"}}); err != nil {
		t.Fatal(err)
	}
	if len(in.Periods) != 2 || in.Periods[0].Label != "2026-02-01 00:30" || in.Periods[1].Label != "2026-01-31 23:30" {
		t.Fatalf("unexpected IST hour buckets: %+v", in.Periods)
	}

	// End-to-end HTTP rendering with cookie and explicit ?tz=.
	n := NewNodes(db)
	n.read, err = storage.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer n.read.Close()
	if err = setPassword(db, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	loginGet := httptest.NewRecorder()
	n.ServeHTTP(loginGet, httptest.NewRequest("GET", "/login", nil))
	if strings.Contains(loginGet.Body.String(), "data-tz=") || !strings.Contains(loginGet.Body.String(), `defer src="`+staticBase+`tz.js"`) {
		t.Fatal("login page must defer tz.js without data-tz")
	}
	nonce := loginGet.Result().Cookies()[0]
	loginPost := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"csrf": {nonce.Value}, "password": {"pw"}}.Encode()))
	loginPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginPost.AddCookie(nonce)
	loginResp := httptest.NewRecorder()
	n.ServeHTTP(loginResp, loginPost)
	session := loginResp.Result().Cookies()[1]

	get := func(target string, tzCookie string) string {
		t.Helper()
		r := httptest.NewRequest("GET", target, nil)
		r.AddCookie(session)
		if tzCookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-tz", Value: tzCookie})
		}
		w := httptest.NewRecorder()
		n.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: status %d", target, w.Code)
		}
		return w.Body.String()
	}
	overviewBody := get("/", "Asia%2FHong_Kong")
	if !strings.Contains(overviewBody, `data-tz="Asia/Hong_Kong"`) || !strings.Contains(overviewBody, "tz=Asia%2FHong_Kong") {
		t.Fatalf("overview did not render Asia/Hong_Kong: %.500s", overviewBody)
	}
	trafficBody := get("/traffic?from=2026-01-31T23:00&to=2026-02-01T01:00&group=hour&tz=Asia/Hong_Kong", "UTC")
	if !strings.Contains(trafficBody, `data-tz="Asia/Hong_Kong"`) || !strings.Contains(trafficBody, `name="tz" value="Asia/Hong_Kong"`) || !strings.Contains(trafficBody, "2026-02-01 00:00") {
		t.Fatal("traffic page did not honor explicit tz")
	}
	auditsBody := get("/audits", "Asia%2FHong_Kong")
	if !strings.Contains(auditsBody, `data-tz="Asia/Hong_Kong"`) || !strings.Contains(auditsBody, "开始 / 结束（UTC&#43;8）") {
		t.Fatal("audits page did not render Asia/Hong_Kong")
	}
	opsBody := get("/operations", "Asia%2FHong_Kong")
	if !strings.Contains(opsBody, `data-tz="Asia/Hong_Kong"`) || !strings.Contains(opsBody, "创建时间（UTC&#43;8）") {
		t.Fatal("operations page did not render Asia/Hong_Kong")
	}
	fallbackBody := get("/", "Local")
	if !strings.Contains(fallbackBody, `data-tz="UTC"`) || !strings.Contains(fallbackBody, "当前时区：UTC") {
		t.Fatal("Local timezone did not fall back to UTC")
	}
}
