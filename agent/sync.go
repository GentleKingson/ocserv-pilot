package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

var releaseVersion string // 由 Agent 打包时注入，不从 Git 标签推断升级能力。

type Config struct {
	Server    string `json:"server"`
	NodeID    int64  `json:"node_id"`
	Token     string `json:"token"`
	Bootstrap bool   `json:"bootstrap,omitempty"`
}

type reporter struct {
	db            *sql.DB
	id            protocol.Identity
	canUpgrade    bool
	server, token string
	http          http.Client
}

func newReporter(db *sql.DB, cfg *Config) (*reporter, error) {
	if cfg == nil {
		return nil, errors.New("缺少节点配置")
	}
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RequestURI() != "/" || u.Fragment != "" || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("中心地址必须为 HTTPS 源地址")
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil || port[0] == '0' {
			return nil, errors.New("中心端口必须为 1 至 65535 且不含前导零")
		}
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cfg.Token)
	if cfg.NodeID <= 0 || err != nil || len(raw) != 32 || strings.ContainsAny(cfg.Token, "\r\n") {
		return nil, errors.New("节点 ID 或 Token 无效")
	}
	c := &reporter{db: db, server: "https://" + u.Host, token: cfg.Token}
	c.id.NodeID = cfg.NodeID
	c.http.Timeout = 8 * time.Second
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if err = db.QueryRow(`SELECT epoch_id, file=? FROM meta,pragma_database_list WHERE name='main'`, defaultAgentDB).Scan(&c.id.EpochID, &c.canUpgrade); err != nil {
		return nil, err
	}
	c.canUpgrade = c.canUpgrade && releaseVersion != ""
	return c, nil
}

// CheckCenter 用空历史批次核验当前世代，不刷新在线状态或领取命令。
func CheckCenter(ctx context.Context, db *sql.DB, cfg *Config) (*protocol.Clock, error) {
	c, err := newReporter(db, cfg)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	ack, err := c.post(ctx, "/agent/history", protocol.Batch{Identity: c.id})
	if err != nil {
		return nil, err
	}
	return estimateClock(start, time.Now(), ack.ServerTime), nil
}

func estimateClock(start, end time.Time, serverTime int64) *protocol.Clock {
	midpoint := start.UnixMilli() + (end.UnixMilli()-start.UnixMilli())/2
	return &protocol.Clock{Offset: float64(midpoint)/1000 - float64(serverTime), RTT: end.Sub(start).Seconds()}
}

type retryHistory struct {
	error
	after time.Time
}

func retryAfter(value string) time.Time {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Now().Add(time.Duration(seconds) * time.Second)
	}
	at, _ := http.ParseTime(value)
	return at
}

func (c *reporter) post(ctx context.Context, path string, body any) (protocol.Receipt, error) {
	var ack protocol.Receipt
	data, err := json.Marshal(body)
	if h, ok := body.(protocol.Heartbeat); ok && len(data) > protocol.MaxHeartbeatBytes {
		// Online 与采样快照共享底层数组，只在超限时复制并省略扩展字段。
		h.Online = slices.Clone(h.Online)
		for i := range h.Online {
			if h.Online[i].Detail != nil {
				h.Online[i].Detail = nil
				h.DetailsOmitted = true
			}
		}
		data, err = json.Marshal(h)
		if len(data) > protocol.MaxHeartbeatBytes {
			return ack, errors.New("心跳基础数据超过 4 MiB")
		}
	}
	if err != nil {
		return ack, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.server+path, bytes.NewReader(data))
	if err != nil {
		return ack, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return ack, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 429, 502, 503, 504:
		return ack, retryHistory{fmt.Errorf("中心响应 HTTP %d", resp.StatusCode), retryAfter(resp.Header.Get("Retry-After"))}
	case 403:
		return ack, errors.New("节点世代待确认或已退休")
	case 409:
		return ack, errors.New("版本落后、冲突或累计回退，请人工核对节点数据库")
	default:
		return ack, fmt.Errorf("中心响应 HTTP %d", resp.StatusCode)
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ack, err
	}
	if len(data) == 1<<20 || json.Unmarshal(data, &ack) != nil || ack.Identity != c.id || ack.ServerTime <= 0 {
		return ack, errors.New("中心确认无效")
	}
	return ack, nil
}

func collectService(ctx context.Context, extra chan protocol.Heartbeat, refreshBans <-chan struct{}) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var log errorWindow
	bansOnly := false
	for {
		var h protocol.Heartbeat
		var e1 error
		if !bansOnly {
			h.Status, e1 = collect(ctx, "status")
			if e1 != nil {
				h.Status = nil
			}
		}
		bans, e2 := collect(ctx, "bans")
		log.report("服务或封禁采集异常", errors.Join(e1, e2))
		if e2 == nil {
			h.Bans = bans
		}
		select {
		case extra <- h:
		case <-ctx.Done():
			return
		}
		select {
		case <-ticker.C:
			bansOnly = false
		case <-refreshBans:
			bansOnly = true
		case <-ctx.Done():
			return
		}
	}
}

func (c *reporter) heartbeats(ctx context.Context, beats, extra <-chan protocol.Heartbeat, refreshBans, resample chan<- struct{}) {
	version := "(devel)"
	if releaseVersion != "" {
		version = "v" + releaseVersion
	} else if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	var clock *protocol.Clock
	var log, resultLog, firstLog, tunerLog errorWindow
	var tunerID string
	var done chan struct{}
	defer func() {
		if done != nil {
			<-done
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			done = nil
			tunerID = ""
		case h := <-beats:
			select {
			case e := <-extra:
				h.Status, h.Bans = e.Status, e.Bans
			default:
			}
			h.Ready = done == nil
			h.CanUpgrade = c.canUpgrade
			if err := c.results(&h); err != nil {
				log.report("读取命令结果失败", err)
				continue
			}
			if c.canUpgrade {
				first, err := c.firstStatus(&h)
				firstLog.report("读取 ocserv 首启状态失败", err)
				h.First = first
				if h.Ocserv == nil && h.Online != nil && !h.Partial {
					s, err := tunerStatus(c.id.NodeID, c.server)
					tunerLog.report("读取调优授权失败", err)
					if s != nil {
						s.RunningID = tunerID
						h.Tuner = s
					}
				}
			}
			start := time.Now()
			h.Identity, h.Version, h.NodeTime, h.Clock = c.id, version, start.Unix(), clock
			ack, err := c.post(ctx, "/agent/heartbeat", h)
			end := time.Now()
			if err == nil {
				clock = estimateClock(start, end, ack.ServerTime)
				err = c.confirmResults(h.Results, ack.Confirmed)
				if len(ack.Confirmed) < len(h.Results) {
					resultLog.report("命令结果待核对", errors.New("中心未确认部分命令结果，请核对保留期和节点数据库"))
				} else {
					resultLog.report("命令结果待核对", nil)
				}
				if err == nil && h.Ready && len(ack.Commands) > 0 {
					for _, cmd := range ack.Commands {
						if cmd.Tuner != nil {
							tunerID = cmd.ID
						}
					}
					done = make(chan struct{})
					go func(finished chan struct{}) {
						defer close(finished)
						refresh := false
						for _, cmd := range ack.Commands {
							if cmd.InstallOcserv != "" && (h.Ocserv == nil || h.Ocserv.InstallTarget != cmd.InstallOcserv) ||
								cmd.Configure != nil && !h.AllowsConfigure(cmd.Configure.Step, cmd.Configure.Ref) ||
								cmd.Tuner != nil && !h.Tuner.Allows(cmd.Tuner.Step, cmd.Tuner.Module) {
								cmd.TTL = 0 // 本轮未声明对应能力，仍按 UUID 记录拒绝或返回已执行结果。
							}
							refresh = refresh || cmd.Action.Kind == "unban"
							if err := c.execute(ctx, start, cmd); err != nil {
								slog.Error("处理命令失败", "error", err)
							}
							if cmd.Configure != nil || cmd.Tuner != nil {
								select {
								case resample <- struct{}{}:
								default:
								}
							}
						}
						if refresh {
							select {
							case refreshBans <- struct{}{}:
							default: // 已有待处理的重采请求。
							}
						}
					}(done)
				}
			}
			log.report("心跳失败", err)
		}
	}
}

func (c *reporter) history(ctx context.Context, ticks <-chan time.Time) {
	var log errorWindow
	var retry retryHistory
	for now := time.Now(); ctx.Err() == nil; {
		if !now.Before(retry.after) {
			err := c.syncHistory(ctx)
			log.report("历史同步失败", err)
			retry, _ = err.(retryHistory)
		}
		select {
		case <-ctx.Done():
			return
		case now = <-ticks:
		}
	}
}

func (c *reporter) syncHistory(ctx context.Context) error {
	for range 10 {
		b, err := c.pending(ctx)
		if err != nil {
			return err
		}
		if len(b.Hours)+len(b.Audits) == 0 {
			return nil
		}
		ack, err := c.post(ctx, "/agent/history", b)
		if err != nil {
			return err
		}
		if err = c.confirm(ctx, b, ack); err != nil {
			return err
		}
		if len(ack.Hours) != len(b.Hours) || len(ack.Audits) != len(b.Audits) {
			return errors.New("中心未确认全部版本，请人工核对节点数据库是否回滚")
		}
		if len(b.Hours) < protocol.BatchSize && len(b.Audits) < protocol.BatchSize {
			return nil
		}
	}
	return nil
}

func (c *reporter) pending(ctx context.Context) (protocol.Batch, error) {
	b := protocol.Batch{Identity: c.id}
	rows, err := c.db.QueryContext(ctx, `SELECT username,hour_start,revision,upload_bytes,download_bytes
        FROM traffic_hourly WHERE revision>acked_revision ORDER BY hour_start,username LIMIT ?`, protocol.BatchSize)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var h protocol.Hour
		if err = rows.Scan(&h.Username, &h.HourStart, &h.Revision, &h.Upload, &h.Download); err != nil {
			rows.Close()
			return b, err
		}
		b.Hours = append(b.Hours, h)
	}
	if err = rows.Close(); err != nil {
		return b, err
	}
	if err = rows.Err(); err != nil {
		return b, err
	}
	rows, err = c.db.QueryContext(ctx, `SELECT session_id,a.revision,a.ended_at,a.reason,a.final_up,a.final_down,a.diff_up,a.diff_down,a.mismatch,
        s.pid,s.username,s.started_at,s.device,s.remote_ip,s.ipv4,s.ipv6,s.base_up,s.base_down,s.counted_up,s.counted_down,s.incomplete,s.counter_reset
        FROM session_audits a JOIN sessions s USING(session_id) ORDER BY a.ended_at,session_id LIMIT ?`, protocol.BatchSize)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var a protocol.Audit
		if err = rows.Scan(&a.SessionID, &a.Revision, &a.EndedAt, &a.Reason, &a.FinalUp, &a.FinalDown, &a.DiffUp, &a.DiffDown, &a.Mismatch,
			&a.PID, &a.Username, &a.StartedAt, &a.Device, &a.RemoteIP, &a.IPv4, &a.IPv6, &a.BaseUp, &a.BaseDown, &a.CountedUp, &a.CountedDown, &a.Incomplete, &a.CounterReset); err != nil {
			return b, err
		}
		b.Audits = append(b.Audits, a)
	}
	return b, rows.Err()
}

func (c *reporter) confirm(ctx context.Context, b protocol.Batch, ack protocol.Receipt) error {
	bad := errors.New("确认键或版本与发送批次不符")

	hours := make(map[protocol.HourKey]bool)
	audits := make(map[protocol.AuditKey]bool)
	for _, h := range b.Hours {
		hours[h.HourKey] = true
	}
	for _, a := range b.Audits {
		audits[a.AuditKey] = true
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, h := range ack.Hours {
		if !hours[h] {
			return bad
		}
		delete(hours, h)
		if _, err = tx.Exec(`UPDATE traffic_hourly SET acked_revision=max(acked_revision,?) WHERE username=? AND hour_start=?`, h.Revision, h.Username, h.HourStart); err != nil {
			return err
		}
	}
	for _, a := range ack.Audits {
		if !audits[a] {
			return bad
		}
		delete(audits, a)
		if _, err = tx.Exec(`DELETE FROM session_audits WHERE session_id=? AND revision=?`, a.SessionID, a.Revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}
