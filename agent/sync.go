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
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

type Config struct {
	Server string `json:"server"`
	NodeID int64  `json:"node_id"`
	Token  string `json:"token"`
}

type reporter struct {
	db            *sql.DB
	id            protocol.Identity
	server, token string
	http          http.Client
	heartbeatOK   chan struct{}
	settled       chan struct{}
}

func newReporter(db *sql.DB, cfg *Config) (*reporter, error) {
	if cfg == nil {
		return nil, errors.New("缺少节点配置")
	}
	u, err := url.Parse(cfg.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RequestURI() != "/" || u.Fragment != "" {
		return nil, errors.New("中心地址必须为 HTTPS 源地址")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cfg.Token)
	if cfg.NodeID <= 0 || err != nil || len(raw) != 32 || strings.ContainsAny(cfg.Token, "\r\n") {
		return nil, errors.New("节点 ID 或 Token 无效")
	}
	c := &reporter{
		db: db, server: "https://" + u.Host, token: cfg.Token,
		heartbeatOK: make(chan struct{}), settled: make(chan struct{}, 1),
	}
	c.id.NodeID = cfg.NodeID
	c.http.Timeout = 8 * time.Second
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if err = db.QueryRow(`SELECT epoch_id FROM meta`).Scan(&c.id.EpochID); err != nil {
		return nil, err
	}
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

// 仅暂时性传输错误允许在下一次成功心跳后提前补传。
type retryHistory struct {
	error
	after time.Time
}

func transportError(err error) error {
	var netErr net.Error
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		(errors.As(err, &netErr) && netErr.Timeout()) {
		return retryHistory{error: err}
	}
	return err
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
		return ack, transportError(err)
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
		return ack, transportError(err)
	}
	if len(data) == 1<<20 || json.Unmarshal(data, &ack) != nil || ack.Identity != c.id || ack.ServerTime <= 0 {
		return ack, errors.New("中心确认无效")
	}
	return ack, nil
}

func collectService(ctx context.Context, extra chan protocol.Heartbeat) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var log errorWindow
	for {
		status, e1 := collect(ctx, "status")
		bans, e2 := collect(ctx, "bans")
		log.report("服务或封禁采集异常", errors.Join(e1, e2))
		var h protocol.Heartbeat
		if e1 == nil {
			h.Status = status
		}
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
		case <-ctx.Done():
			return
		}
	}
}

func (c *reporter) heartbeats(ctx context.Context, beats, extra <-chan protocol.Heartbeat) {
	version := "(devel)"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	var clock *protocol.Clock
	var log, resultLog errorWindow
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
		case h := <-beats:
			select {
			case e := <-extra:
				h.Status, h.Bans = e.Status, e.Bans
			default:
			}
			if err := c.results(&h); err != nil {
				log.report("读取命令结果失败", err)
				continue
			}
			h.Ready = done == nil
			start := time.Now()
			h.Identity, h.Version, h.NodeTime, h.Clock = c.id, version, start.Unix(), clock
			ack, err := c.post(ctx, "/agent/heartbeat", h)
			end := time.Now()
			if err == nil {
				select {
				case c.heartbeatOK <- struct{}{}:
				default:
				}
				clock = estimateClock(start, end, ack.ServerTime)
				err = c.confirmResults(h.Results, ack.Confirmed)
				if len(ack.Confirmed) < len(h.Results) {
					resultLog.report("命令结果待核对", errors.New("中心未确认部分命令结果，请核对保留期和节点数据库"))
				} else {
					resultLog.report("命令结果待核对", nil)
				}
				if err == nil && h.Ready && len(ack.Commands) > 0 {
					done = make(chan struct{})
					go func(finished chan struct{}) {
						defer close(finished)
						for _, cmd := range ack.Commands {
							if err := c.execute(ctx, start, cmd); err != nil {
								slog.Error("处理命令失败", "error", err)
							}
						}
					}(done)
				}
			}
			log.report("心跳失败", err)
		}
	}
}

func (c *reporter) history(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var log errorWindow
	var fast bool
	for ctx.Err() == nil {
		err := c.syncHistory(ctx)
		log.report("历史同步失败", err)
		retry, temporary := err.(retryHistory)
		var recovered <-chan struct{}
		if temporary && !fast {
			recovered = c.heartbeatOK
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				fast = false
			case <-recovered:
				fast = true
			case <-c.settled:
				// 失败期间继续落库，由恢复心跳或定期同步统一补传。
				if err != nil {
					continue
				}
				fast = false
			}
			if !time.Now().Before(retry.after) {
				break wait
			}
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
