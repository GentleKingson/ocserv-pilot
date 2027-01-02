package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
)

//go:embed templates/* static/*
var assets embed.FS

// CSS 通过相对路径引用图片，整套静态资源共用一个内容指纹。
var staticBase = func() string {
	hash := sha256.New()
	err := fs.WalkDir(assets, "static", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := assets.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s:%d:", path, len(data))
		hash.Write(data)
		return nil
	})
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("/static/%x/", hash.Sum(nil)[:16])
}()

// Box 可单独指定 Agent 安装版本，不能用它标识控制台构建。
var releaseVersion string
var buildVersion string

type buildInfo struct{ Label, Revision string }

func consoleBuild(version string, info *debug.BuildInfo) buildInfo {
	if version != "" {
		return buildInfo{Label: "v" + version}
	}
	build := buildInfo{Label: "dev"}
	if info == nil {
		return build
	}
	modified := false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			build.Revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if build.Revision != "" {
		build.Label += fmt.Sprintf(" + %.7s", build.Revision)
		if modified {
			build.Label += "*"
		}
	}
	return build
}

var consoleVersion = func() buildInfo {
	info, _ := debug.ReadBuildInfo()
	return consoleBuild(buildVersion, info)
}()

var releasesURL = "https://api.github.com/repos/GentleKingson/ocserv-pilot/releases"
var releaseTag = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$`)

type release struct {
	Tag                          string    `json:"tag_name"`
	Published                    time.Time `json:"published_at"`
	Prerelease, Draft, Immutable bool
	Body                         string
}

func githubReleases(ctx context.Context, rc bool) ([]release, error) {
	endpoint := releasesURL + "/latest"
	if rc {
		endpoint = releasesURL + "?per_page=100"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub Releases: %s", res.Status)
	}
	const maxBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("GitHub Releases 响应超过 4 MiB")
	}
	var releases []release
	if rc {
		err = json.Unmarshal(data, &releases)
	} else {
		releases = make([]release, 1)
		err = json.Unmarshal(data, &releases[0])
	}
	return releases, err
}

func latestAgentVersion(ctx context.Context) (string, error) {
	rc := strings.Contains(releaseVersion, "-rc.")
	releases, err := githubReleases(ctx, rc)
	if err != nil {
		return "", err
	}
	var latest release
	for _, r := range releases {
		if r.Draft || r.Prerelease != rc || !releaseTag.MatchString(r.Tag) || strings.Contains(r.Tag, "-rc.") != rc {
			continue
		}
		if r.Published.After(latest.Published) {
			latest = r
		}
	}
	if latest.Tag == "" {
		return "", errors.New("未找到同渠道的 Agent 发布版本")
	}
	return latest.Tag[1:], nil
}

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"static":        func() string { return staticBase },
	"nodeLabel":     func(name string, id int64) string { return fmt.Sprintf("%s #%d", name, id) },
	"release":       func() string { return releaseVersion },
	"ocservRelease": func() string { return protocol.OcservRelease },
	"tunerRelease":  func() string { return protocol.TunerRelease },
	"tunerAction":   tunerAction,
	"tunerLabel":    tunerLabel,
	"build":         func() buildInfo { return consoleVersion },
	"packaged":      func() bool { return buildVersion != "" },
	"parts":         strings.Fields,
	"join":          strings.Join,
	"ipv4":          ocserv.IPv4Address,
	"size":          func(v int64) string { return units(float64(v)) }, "rate": units,
	"percent": func(n, total int64) string { return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total)) },
	"reason": func(code string) string {
		switch code {
		case "disconnect":
			return "正常断开"
		case "missing":
			return "未收到断开通知"
		case "late":
			return "延迟补录"
		case "ambiguous":
			return "匹配冲突"
		case "short":
			return "短时连接"
		}
		return code
	},
	"elapsed": func(now, start int64) int64 { return max(0, now-start) },
	"duration": func(now, start int64) string {
		seconds := max(0, now-start)
		return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	},
	"compact": func(value string) string {
		number, unit, _ := strings.Cut(value, " ")
		if strings.Contains(number, ".") {
			number = strings.TrimRight(strings.TrimRight(number, "0"), ".")
		}
		return number + " " + unit
	},
	"uptime": func(seconds int64) string {
		if seconds < 3600 {
			return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
		}
		return fmt.Sprintf("%d 天 %02d:%02d", seconds/86400, seconds/3600%24, seconds/60%60)
	},
}).ParseFS(assets, "templates/*"))

func loadLocation(name string) (*time.Location, bool) {
	if name == "" || len(name) > 64 || name == "Local" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "..") || strings.Contains(name, "//") {
		return nil, false
	}
	for i := range len(name) {
		c := name[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '/' || c == '_' || c == '-' || c == '+') {
			return nil, false
		}
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, false
	}
	return loc, true
}

func resolveLocation(r *http.Request) (*time.Location, bool) {
	if q := r.URL.Query().Get("tz"); q != "" {
		if loc, ok := loadLocation(q); ok {
			return loc, true
		}
	}
	if c, err := r.Cookie("__Host-tz"); err == nil {
		if raw, err := url.QueryUnescape(c.Value); err == nil {
			if loc, ok := loadLocation(raw); ok {
				return loc, false
			}
		}
	}
	return time.UTC, false
}

func tzOffset(t time.Time) string {
	_, offset := t.Zone()
	if offset == 0 {
		return "UTC"
	}
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	hours, mins := offset/3600, (offset%3600)/60
	if mins == 0 {
		return fmt.Sprintf("UTC%s%d", sign, hours)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, hours, mins)
}

func units(v float64) string {
	if v < 0 {
		return "-" + units(-v)
	}
	for _, unit := range []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"} {
		if v < 1000 {
			if unit == "B" {
				return fmt.Sprintf("%.0f B", v)
			}
			return fmt.Sprintf("%.2f %s", v, unit)
		}
		v /= 1000
	}
	return fmt.Sprintf("%.2f ZB", v)
}

var forbidden = errors.New("页面已过期，请刷新后重试")
var badInput = errors.New("请求参数无效，请检查后重试")
var titles = map[string]string{"/": "总览", "/nodes": "节点", "/online": "活跃连接", "/traffic": "流量分析", "/audits": "连接日志", "/operations": "运维", "/password": "修改密码"}

func (n *Nodes) web(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/static/") && fs.ValidPath(r.URL.Path[1:]) {
		path := r.URL.Path[1:]
		if name, ok := strings.CutPrefix(r.URL.Path, staticBase); ok {
			path = "static/" + name
			w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		}
		http.ServeFileFS(w, r, assets, path)
		return
	}
	err := n.admin(w, r)
	switch err {
	case nil:
	case http.ErrNoCookie:
		http.Redirect(w, r, "/login", 303)
	case forbidden:
		http.Error(w, err.Error(), 403)
	case badInput, sql.ErrNoRows:
		http.Error(w, badInput.Error(), 400)
	default:
		slog.Error("管理请求失败", "error", err)
		http.Error(w, "服务端处理失败，请稍后重试", 500)
	}
}

func (n *Nodes) admin(w http.ResponseWriter, r *http.Request) error {
	path := r.URL.Path
	if r.Method == "POST" {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if r.ParseForm() != nil {
			return badInput
		}
	} else if r.Method != "GET" {
		http.Error(w, "不支持该请求方式", 405)
		return nil
	}
	if path == "/login" {
		return n.login(w, r)
	}
	if r.Method == "GET" && titles[path] == "" || r.Method == "POST" && path != "/nodes" && path != "/logout" && path != "/operations" && path != "/password" && path != "/server-upgrade" {
		http.NotFound(w, r)
		return nil
	}
	csrf, err := n.session(w, r)
	if err != nil {
		return err
	}
	if path == "/password" {
		return n.passwordPage(w, r, csrf)
	}
	if path == "/server-upgrade" {
		return n.serverUpgrade(w, r)
	}
	if r.Method == "POST" && path == "/operations" {
		if err = n.enqueue(r.PostForm); err == badInput {
			if r.PostForm.Get("action") == "preview_ocserv" {
				http.Error(w, "请检查域名、证书标识、地址池容量与连接上限。DNS 限 1 至 4 个 IPv4 地址，分流限 1 至 32 个网段。若填写无误，请刷新核对节点状态。", 400)
				return nil
			}
			http.Error(w, "目标状态已变化，请刷新后核对目标再重试。", 400)
			return nil
		} else if err != nil {
			return err
		}
		http.Redirect(w, r, "/operations", 303)
		return nil
	}
	if r.Method == "POST" && path == "/nodes" {
		form := r.PostForm
		id, err := strconv.ParseInt(form.Get("id"), 10, 64)
		action := form.Get("action")
		if action != "create" && (err != nil || id <= 0) {
			return badInput
		}
		var token string
		switch action {
		case "create", "rename":
			name := strings.TrimSpace(form.Get("name"))
			if name == "" || len(name) > 256 {
				return badInput
			}
			if action == "rename" {
				return n.db.QueryRow(`UPDATE nodes SET name=? WHERE id=? RETURNING id`, name, id).Scan(&id)
			}
			if releaseVersion != "" && form.Get("bootstrap") == "" && !form.Has("tuner_install") && form.Get("tuner_scope") == "" {
				version, lookupErr := latestAgentVersion(r.Context())
				if lookupErr != nil {
					slog.Warn("查询 Agent 版本失败，沿用中心版本", "error", lookupErr)
				} else {
					w.Header().Set("X-Agent-Version", version)
				}
			}
			id, token, err = n.Create(name)
		case "rotate":
			token, err = n.Rotate(id)
		case "revoke":
			return n.Revoke(id)
		case "confirm":
			return n.Confirm(id, form.Get("epoch"))
		default:
			return badInput
		}
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, err = fmt.Fprintf(w, "node_id: %d\ntoken: %s", id, token)
		return err
	}
	loc, explicitTZ := resolveLocation(r)
	p := page{Path: path, Title: titles[path], CSRF: csrf, ReturnTo: r.URL.RequestURI(), Now: time.Now().UTC(), Loc: loc, ExplicitTZ: explicitTZ}
	if err = p.loadNodes(n); err != nil {
		return err
	}
	switch path {
	case "/":
		if p.Rates, err = n.recentRates(p.Now); err != nil {
			return err
		}
		err = p.overview(n.read)
	case "/operations":
		err = p.operations(n.read, r.URL.Query())
	case "/traffic", "/audits":
		err = p.history(n.read, r.URL.Query())
	}
	if err == badInput && p.History() {
		if p.Error == "" {
			p.Error = err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
	} else if err != nil {
		return err
	}
	return pages.ExecuteTemplate(w, "layout", &p)
}

type nodeView struct {
	ID                           int64
	Name, State, Version, Epoch  string
	Authorized, Fresh, Stale     bool
	Last                         *int64
	Clock                        *protocol.Clock
	Pending                      []string
	ServiceStale, RecentRestart  bool
	UpgradeTarget, UpgradeStatus string
	InstallTarget, InstallStatus string
	FirstBusy, FirstError        string
	CanConfigure                 bool
	Draft                        *protocol.FirstConfig
	Tuning                       tunerView
	Snapshot
}

type page struct {
	Path, Title, CSRF, Error, ReturnTo     string
	Now                                    time.Time
	Loc                                    *time.Location
	ExplicitTZ                             bool
	Nodes                                  []nodeView
	Online, Users, Connections, ValidRates int
	Up, Down                               float64
	Incomplete                             bool
	Today, Month                           *volume
	TodayURL, MonthURL                     string
	Rates                                  []ratePoint
	Node                                   int64
	InvalidNode                            string
	User, From, To, Group, Next, Prev      string
	FromUTC, ToUTC                         string
	ChartStart, ChartLast                  int64
	Periods                                []bucket
	Ranking                                []volume
	Audits                                 []auditView
	Commands                               []commandView
}

func (p page) location() *time.Location {
	if p.Loc != nil {
		return p.Loc
	}
	return time.UTC
}

func (p page) TZAttr() string {
	if p.Loc == nil {
		return ""
	}
	return p.Loc.String()
}

func (p page) TZName() string { return p.location().String() }

func (p page) TZLabel() string { return tzOffset(p.Now.In(p.location())) }

func (p page) KeepTZ() bool { return p.ExplicitTZ || p.TZName() != "UTC" }

func (p page) NowClock() string {
	t := p.Now.In(p.location())
	return t.Format("15:04:05") + " " + tzOffset(t)
}

func (p page) Stamp(v int64) string {
	return time.Unix(v, 0).In(p.location()).Format("2006-01-02 15:04:05")
}

func (p page) ShortStamp(v int64) string {
	t := time.Unix(v, 0).In(p.location())
	now := p.Now.In(t.Location())
	if t.Year() != now.Year() {
		return p.Stamp(v)
	}
	if t.YearDay() != now.YearDay() {
		return t.Format("01-02 15:04:05")
	}
	return t.Format("15:04:05")
}

func (p page) StampTZ(v int64) string {
	t := time.Unix(v, 0).In(p.location())
	return t.Format("2006-01-02 15:04:05") + " " + tzOffset(t)
}

func (p page) Relative(stamp int64) string {
	seconds := p.Now.Unix() - stamp
	switch {
	case seconds < 0:
		return p.StampTZ(stamp)
	case seconds < 5:
		return "刚刚"
	case seconds < 60:
		return fmt.Sprintf("%d 秒前", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%d 分钟前", seconds/60)
	case seconds < 86400:
		return fmt.Sprintf("%d 小时前", seconds/3600)
	default:
		return fmt.Sprintf("%d 天前", seconds/86400)
	}
}

func (p *page) History() bool { return p.Path == "/traffic" || p.Path == "/audits" }

func (p *page) WaitingOnly() bool {
	waiting := false
	for _, node := range p.Nodes {
		if node.Fresh {
			return false
		}
		waiting = waiting || node.Ocserv != nil
	}
	return waiting
}

// 等待心跳、待接入和已吊销的节点不计为采集异常。
func (p *page) NodeIssues() int {
	count := 0
	for _, node := range p.Nodes {
		if node.Stale || node.Fresh && node.Partial {
			count++
		}
	}
	return count
}

func (p *page) TrendJSON() (string, error) {
	if p.Path == "/" {
		data, err := json.Marshal(p.Rates)
		return string(data), err
	}
	data, err := json.Marshal(p.Periods)
	return string(data), err
}

func (p *page) PeriodTotal() *volume {
	if len(p.Periods) == 0 {
		return nil
	}
	var total volume
	for _, v := range p.Periods {
		total.Up += v.Up
		total.Down += v.Down
	}
	return &total
}

func (p *page) loadNodes(n *Nodes) error {
	upgrades := make(map[int64]string)
	installs := make(map[int64]string)
	first := make(map[int64]nodeView)
	tuning := make(map[int64]tunerView)
	if p.Path == "/nodes" {
		active, err := n.read.Query(`SELECT node_id,sent,json_extract(action,'$.InstallOcserv') IS NOT NULL FROM commands JOIN node_epochs USING(node_id,epoch_id)
 WHERE state='current' AND result IS NULL AND created_at>unixepoch()-900 AND (sent OR expires_at>unixepoch())
 AND coalesce(json_extract(action,'$.Upgrade'),json_extract(action,'$.InstallOcserv')) IS NOT NULL`)
		if err != nil {
			return err
		}
		defer active.Close()
		for active.Next() {
			var id int64
			var sent, install bool
			if err := active.Scan(&id, &sent, &install); err != nil {
				return err
			}
			if install {
				installs[id] = "首装排队中"
				if sent {
					installs[id] = "首装已下发"
				}
				continue
			}
			upgrades[id] = "等待升级"
			if sent {
				upgrades[id] = "升级中"
			}
		}
		if err := active.Err(); err != nil {
			return err
		}
		// 分别取本世代最近的首启和调优操作，失败后仍可修改上次提交的字段。
		last, err := n.read.Query(`SELECT node_id, action, created_at, tuner_report,
 coalesce(result, CASE WHEN sent AND created_at+900>unixepoch() THEN 'sent' WHEN sent THEN 'unknown'
 WHEN expires_at>unixepoch() THEN 'pending' ELSE 'expired' END)
 FROM commands WHERE rowid IN (SELECT max(c.rowid) FROM commands c JOIN node_epochs USING(node_id,epoch_id)
 WHERE state='current' AND coalesce(json_extract(action,'$.Configure'),json_extract(action,'$.Tuner')) IS NOT NULL
 GROUP BY node_id, json_extract(action,'$.Tuner') IS NOT NULL)`)
		if err != nil {
			return err
		}
		defer last.Close()
		for last.Next() {
			var v nodeView
			var data, code string
			var action commandAction
			var created int64
			var report []byte
			if err := last.Scan(&v.ID, &data, &created, &report, &code); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(data), &action); err != nil {
				return err
			}
			if action.Tuner != nil {
				t := tunerView{Task: *action.Tuner, Created: created, Code: code, commandOutcome: outcomes[code]}
				if report != nil {
					if err := json.Unmarshal(report, &t.Report); err != nil {
						return err
					}
				}
				tuning[v.ID] = t
				continue
			}
			v.Draft = action.Configure.Config
			switch code {
			case "pending", "sent":
				v.FirstBusy = map[string]string{"preview": "配置预检", "start": "首次启动", "enable": "设置自启"}[action.Configure.Step] + " · " + outcomes[code].Status
			case "success":
			default:
				v.FirstError = strings.TrimSpace(outcomes[code].Status + " " + outcomes[code].Detail)
			}
			first[v.ID] = v
		}
		if err := last.Err(); err != nil {
			return err
		}
	}
	rows, err := n.read.Query(`SELECT id,name,token_hash IS NOT NULL,last_heartbeat,coalesce(version,''),clock_offset_seconds,clock_rtt_seconds,
 coalesce((SELECT epoch_id FROM node_epochs WHERE node_id=id AND state='current'),''),
 (SELECT group_concat(epoch_id) FROM node_epochs WHERE node_id=id AND state='pending') FROM nodes ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	users := map[string]bool{}
	for rows.Next() {
		var v nodeView
		var offset, rtt *float64
		var pending *string
		if err = rows.Scan(&v.ID, &v.Name, &v.Authorized, &v.Last, &v.Version, &offset, &rtt, &v.Epoch, &pending); err != nil {
			return err
		}
		if pending != nil {
			v.Pending = strings.Split(*pending, ",")
		}
		if offset != nil && rtt != nil {
			v.Clock = &protocol.Clock{Offset: *offset, RTT: *rtt}
		}
		if s := n.Latest(v.ID); v.Authorized && s.EpochID == v.Epoch {
			v.Snapshot = s
		}
		v.UpgradeStatus = upgrades[v.ID]
		v.InstallStatus = installs[v.ID]
		v.Tuning = tuning[v.ID]
		if v.Tuning.Code == "failed" {
			v.Tuning.Detail = "请检查 Tuner 安装日志"
		}
		if v.Tuning.Report != nil && p.Now.Unix() >= v.Tuning.Created+300 {
			v.Tuning.Report = nil
			v.Tuning.Status = "结果已过期，请重新采样"
		}
		if prev, ok := first[v.ID]; ok {
			v.FirstBusy, v.FirstError, v.Draft = prev.FirstBusy, prev.FirstError, prev.Draft
		}
		if v.Ocserv != nil && v.Ocserv.RunningID != "" && !v.Offline(p.Now) {
			v.InstallStatus = "ocserv 安装中"
		}
		if p.Path == "/nodes" && v.UpgradeStatus == "" && v.InstallStatus == "" && v.FirstBusy == "" && !v.Offline(p.Now) && !v.Tuning.Busy() {
			if len(v.Pending) == 0 {
				v.Tuning.Ready = v.Tuner != nil && v.Tuner.RunningID == ""
				v.InstallTarget = installTarget(v.Ocserv)
				v.CanConfigure = v.First != nil && !v.CollectionFailed
				if v.First != nil && v.First.Config != nil {
					v.Draft = v.First.Config
				}
			}
			v.UpgradeTarget = upgradeTarget(v.Heartbeat)
			if !v.CanUpgrade && protocol.NewerRelease(releaseVersion, v.Version) {
				v.UpgradeStatus = "需手动升级"
			}
		}
		switch {
		case !v.Authorized:
			v.State = "已吊销"
		case v.Received.IsZero() && v.Last == nil && v.Epoch == "":
			v.State = "待接入"
		case v.Received.IsZero() && (v.Last == nil || p.Now.Sub(time.Unix(*v.Last, 0)) < offlineAfter):
			v.State = "等待心跳"
		case v.Offline(p.Now):
			v.State, v.Stale = "离线", true
			v.Ocserv = nil
			v.First = nil
			v.Tuner = nil
		case v.Ocserv != nil:
			p.Online++
			v.State = "在线"
		default:
			p.Online++
			if v.StatusAt.IsZero() {
				v.ServiceStale = p.Now.Sub(v.WaitingSince) >= statusAfter
			} else {
				v.ServiceStale = p.Now.Sub(v.StatusAt) >= statusAfter || v.StatusAt.Before(v.WaitingSince)
				v.RecentRestart = !v.ServiceStale && !v.Service.ClockIssue && p.Now.Sub(v.RestartedAt) < 10*time.Minute
			}
			if v.CollectionFailed || p.Now.Sub(v.OnlineAt) >= 30*time.Second {
				v.State, v.Stale = "采集异常", true
				p.Incomplete = true
			} else {
				v.Fresh = true
				v.State = "在线"
				if v.Partial {
					v.State = "部分数据"
					p.Incomplete = true
				}
				for _, u := range v.Online {
					users[u.Username] = true
				}
				up, down, valid := sumRates(v.Online)
				p.Connections += len(v.Online)
				p.ValidRates += valid
				p.Up += up
				p.Down += down
			}
		}
		p.Nodes = append(p.Nodes, v)
	}
	p.Users = len(users)
	return rows.Err()
}
