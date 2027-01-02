package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/storage"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

var invalid = errors.New("上报内容无效")
var conflict = errors.New("版本落后、内容冲突或累计回退，请人工核对节点数据库")

func validID(s string) bool {
	u, err := uuid.Parse(s)
	return err == nil && u != uuid.Nil && u.String() == s
}

func (n *Nodes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !strings.HasPrefix(r.URL.Path, "/agent/") {
		n.web(w, r)
		return
	}
	var h protocol.Heartbeat
	var b protocol.Batch
	var body any
	switch r.Method + " " + r.URL.Path {
	case "POST /agent/heartbeat":
		body = &h
	case "POST /agent/history":
		body = &b
	default:
		http.NotFound(w, r)
		return
	}
	auth := r.Header.Get("Authorization")
	if !validBearer(auth) {
		http.Error(w, unauthorized.Error(), http.StatusUnauthorized)
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, protocol.MaxHeartbeatBytes))
	if body == &b {
		dec.DisallowUnknownFields()
	}
	if dec.Decode(body) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, invalid.Error(), 400)
		return
	}
	var ack protocol.Receipt
	var err error
	if body == &h {
		ack.Identity = h.Identity
		err = n.heartbeat(r.Context(), auth, h, &ack)
	} else {
		ack.Identity = b.Identity
		err = n.history(r.Context(), auth, b, &ack)
	}
	switch err {
	case nil:
		ack.ServerTime = time.Now().Unix()
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(ack); err != nil {
			slog.Error("写入节点确认失败", "error", err)
		}
	case invalid:
		http.Error(w, err.Error(), 400)
	case unauthorized:
		http.Error(w, err.Error(), 401)
	case wrongEpoch:
		http.Error(w, err.Error(), 403)
	case conflict:
		http.Error(w, err.Error(), 409)
	default:
		slog.Error("节点同步失败", "error", err)
		http.Error(w, "同步失败", 500)
	}
}

func parseService(h protocol.Heartbeat) (*serviceStatus, error) {
	if h.Status == nil {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(h.Status, &fields) != nil || fields == nil {
		return nil, invalid
	}
	// occtl 各版的附加字段不同。某一项损坏不应导致整批在线连接失效。
	read := func(key string) *int64 {
		raw := fields[key]
		if raw == nil {
			return nil
		}
		var value *int64
		if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 ||
			(key != "Total authentication failures" && *value > 1<<32-1) || (key == "raw_up_since" && *value == 0) {
			return nil
		}
		return value
	}
	s := &serviceStatus{Started: read("raw_up_since"), Uptime: read("uptime"), Failures: read("Total authentication failures")}
	if s.Started != nil && s.Uptime != nil {
		// 两项都来自节点，不能用中心的墙钟判断服务是否重启。
		age := h.NodeTime - *s.Started - *s.Uptime
		s.ClockIssue = age < -1 || age >= int64(offlineAfter.Seconds())
	}
	return s, nil
}

func (n *Nodes) heartbeat(ctx context.Context, auth string, h protocol.Heartbeat, ack *protocol.Receipt) error {
	if h.NodeID <= 0 || !validID(h.EpochID) || h.NodeTime <= 0 || h.Version == "" || h.Clock != nil && h.Clock.RTT < 0 {
		return invalid
	}
	if setup := h.Ocserv; setup != nil {
		if setup.Platform == "" || len(setup.Platform) > 64 || setup.Arch != "amd64" && setup.Arch != "arm64" || len(setup.PackageVersion) > 128 ||
			len(setup.InstallTarget) > 64 || setup.RunningID != "" && !validID(setup.RunningID) ||
			setup.State != "" && setup.State != "blocked" && setup.State != "installed" ||
			h.Online != nil || h.Partial || h.DetailsOmitted || h.Status != nil || h.Bans != nil {
			return invalid
		}
	}
	if s := h.Tuner; s != nil && (h.Ocserv != nil || h.Online == nil || h.Partial || !s.Service && (!s.Install || s.Dedicated) ||
		s.RunningID != "" && (h.Ready || !validID(s.RunningID))) {
		return invalid
	}
	if first := h.First; first != nil {
		if first.State != "ready" && !validID(first.ID) || first.State != "preview" && (first.Config != nil || len(first.Exits) != 0) {
			return invalid
		}
		switch first.State {
		case "ready":
			if first.ID != "" || !h.AllowsConfigure("preview", "") {
				return invalid
			}
		case "preview":
			if !h.AllowsConfigure("start", first.ID) || first.Config == nil || !first.Config.Valid() || len(first.Exits) != max(1, len(first.Config.Routes)) {
				return invalid
			}
			for _, dev := range first.Exits {
				if len(dev) == 0 || len(dev) > 15 {
					return invalid
				}
			}
		case "verified":
			if !h.AllowsConfigure("enable", first.ID) {
				return invalid
			}
		case "started", "enabled", "unknown":
		default:
			return invalid
		}
	}
	status, err := parseService(h)
	if err != nil {
		return err
	}
	h.Status = nil
	if len(h.Results) > protocol.BatchSize {
		return invalid
	}
	for _, r := range h.Results {
		if !validID(r.ID) || !r.Valid() {
			return invalid
		}
		if p := r.Installed; p != nil && (h.Ocserv != nil || r.Code != "success" || len(p.Platform) > 64 ||
			len(p.PackageVersion) > 128 || p.ExpectedVersion() == "" || p.InstallTarget != "" || p.RunningID != "" || p.State != "") {
			return invalid
		}
	}
	bans, skipped, err := parseBans(h.Bans)
	if err != nil {
		return err
	}
	seen := make(map[int]bool)
	sessions := make(map[string]bool)
	for i, u := range h.Online {
		if !u.Detail.Valid() {
			h.Online[i].Detail = nil
		}
		if (u.CountedUp == nil) != (u.CountedDown == nil) || u.CountedUp != nil && (*u.CountedUp < 0 || *u.CountedDown < 0) {
			return invalid
		}
		if !validID(u.SessionID) || sessions[u.SessionID] || u.PID <= 0 || seen[u.PID] || u.State != "connected" ||
			u.Username == "" || u.Device == "" || u.ConnectedAt <= 0 || u.UpRate < 0 || u.DownRate < 0 {
			return invalid
		}
		seen[u.PID] = true
		sessions[u.SessionID] = true
	}
	conn, err := n.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(tx, h.Identity, auth, true); err != nil {
		if err == wrongEpoch {
			if e := tx.Commit(); e != nil {
				return e
			}
		}
		return err
	}
	now := time.Now()
	var offset, rtt *float64
	if h.Clock != nil {
		offset, rtt = &h.Clock.Offset, &h.Clock.RTT
	}
	_, err = tx.Exec(`UPDATE nodes SET last_heartbeat=?,version=?,clock_offset_seconds=?,clock_rtt_seconds=? WHERE id=?`, now.Unix(), h.Version, offset, rtt, h.NodeID)
	if err != nil {
		return err
	}
	unbanned := make(map[string]bool)
	if err = exchange(tx, h, ack, unbanned); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if skipped > 0 {
		slog.Warn("跳过无效封禁记录", "node_id", h.NodeID, "count", skipped)
	}
	if status != nil && (status.Started == nil || status.Uptime == nil || status.Failures == nil) {
		slog.Warn("服务指标缺失或无效", "node_id", h.NodeID)
	}
	up, down, valid := sumRates(h.Online)
	sample := rateSample{received: now, up: up, down: down,
		valid:   valid > 0 || h.Online != nil && len(h.Online) == 0 && !h.Partial,
		partial: h.Partial || valid < len(h.Online)}
	n.mu.Lock()
	defer n.mu.Unlock()
	h.Results = nil
	if h.Ocserv != nil {
		// 待部署节点没有速率样本，也不影响其他节点的完整性。
		delete(n.pendingRates, h.NodeID)
		n.latest[h.NodeID] = Snapshot{Heartbeat: h, Received: now}
		return nil
	}
	q := n.pendingRates[h.NodeID]
	q.older, q.newer = q.newer, sample
	n.pendingRates[h.NodeID] = q
	s := n.latest[h.NodeID]
	s.updateService(now, status)
	s.CollectionFailed = h.Online == nil
	if h.Online == nil {
		h.Online = s.Online
		h.DetailsOmitted = s.DetailsOmitted
	} else {
		s.OnlineAt = now
	}
	if h.Bans != nil {
		s.BanList, s.InvalidBans, s.BansAt = bans, skipped, now
		h.Bans = nil
	}
	if len(unbanned) > 0 {
		// 页面可能仍在读取上一份快照；同一心跳携带的列表也可能采于解封之前。
		s.BanList = slices.DeleteFunc(slices.Clone(s.BanList), func(b ban) bool { return unbanned[b.IP] })
	}
	s.Heartbeat, s.Received = h, now
	n.latest[h.NodeID] = s
	return nil
}

const retention = 30 * 24 * 60 * 60

func (n *Nodes) history(ctx context.Context, auth string, b protocol.Batch, ack *protocol.Receipt) error {
	if b.NodeID <= 0 || !validID(b.EpochID) || len(b.Hours) > protocol.BatchSize || len(b.Audits) > protocol.BatchSize {
		return invalid
	}
	for _, h := range b.Hours {
		if h.Username == "" || h.HourStart < 0 || h.HourStart%3600 != 0 || h.Revision <= 0 || h.Upload < 0 || h.Download < 0 {
			return invalid
		}
	}
	for _, a := range b.Audits {
		if !validID(a.SessionID) || a.Revision <= 0 || a.EndedAt <= 0 || a.Username == "" || a.PID <= 0 || a.Reason == "" {
			return invalid
		}
	}
	tx, err := n.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(tx, b.Identity, auth, false); err != nil {
		return err
	}
	for _, h := range b.Hours {
		result, err := tx.Exec(`INSERT INTO traffic_hourly(node_id,epoch_id,username,hour_start,upload_bytes,download_bytes,revision)
            VALUES(?,?,?,?,?,?,?) ON CONFLICT(node_id,epoch_id,username,hour_start) DO UPDATE SET
            upload_bytes=excluded.upload_bytes,download_bytes=excluded.download_bytes,revision=excluded.revision
            WHERE (excluded.revision>revision AND excluded.upload_bytes>=upload_bytes AND excluded.download_bytes>=download_bytes)
            OR (excluded.revision=revision AND excluded.upload_bytes=upload_bytes AND excluded.download_bytes=download_bytes)`,
			b.NodeID, b.EpochID, h.Username, h.HourStart, h.Upload, h.Download, h.Revision)
		if err = accepted(result, err); err == conflict {
			var revision int64
			if e := tx.QueryRow(`SELECT revision FROM traffic_hourly WHERE node_id=? AND epoch_id=? AND username=? AND hour_start=?`, b.NodeID, b.EpochID, h.Username, h.HourStart).Scan(&revision); e != nil {
				return e
			}
			if revision > h.Revision {
				continue
			}
		}
		if err != nil {
			return err
		}
		ack.Hours = append(ack.Hours, h.HourKey)
	}
	cutoff := time.Now().Unix() - retention
	for _, a := range b.Audits {
		if a.EndedAt < cutoff {
			// 迟到断线可能把原先的异常结算时间校正到保留期外。
			if _, err = tx.Exec(`DELETE FROM session_audits WHERE node_id=? AND epoch_id=? AND session_id=? AND revision<?`,
				b.NodeID, b.EpochID, a.SessionID, a.Revision); err != nil {
				return err
			}
		} else {
			detail, err := json.Marshal(a)
			if err != nil {
				return err
			}
			result, err := tx.Exec(`INSERT INTO session_audits(node_id,epoch_id,session_id,revision,ended_at,username,detail)
                VALUES(?,?,?,?,?,?,?) ON CONFLICT(node_id,epoch_id,session_id) DO UPDATE SET
                revision=excluded.revision,ended_at=excluded.ended_at,username=excluded.username,detail=excluded.detail
                WHERE excluded.revision>revision OR (excluded.revision=revision AND excluded.detail=detail)`,
				b.NodeID, b.EpochID, a.SessionID, a.Revision, a.EndedAt, a.Username, string(detail))
			if err = accepted(result, err); err == conflict {
				var revision int64
				if e := tx.QueryRow(`SELECT revision FROM session_audits WHERE node_id=? AND epoch_id=? AND session_id=?`, b.NodeID, b.EpochID, a.SessionID).Scan(&revision); e != nil {
					return e
				}
				if revision > a.Revision {
					continue
				}
			}
			if err != nil {
				return err
			}
		}
		ack.Audits = append(ack.Audits, a.AuditKey)
	}
	return tx.Commit()
}

func accepted(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return conflict
	}
	return nil
}

// 仅在回环地址接收本机 TLS 反向代理的请求。
func Run(ctx context.Context, db *sql.DB, path, addr string) error {
	if ctx.Err() != nil {
		return nil
	}
	n := NewNodes(db)
	if path == defaultServerDB && buildVersion != "" {
		n.upgradeBase = "/run/ocservpilot-server-upgrade"
	}
	read, err := storage.OpenReader(path)
	if err != nil {
		return err
	}
	defer read.Close()
	n.read = read
	// 重启后尚未上报的已接入节点也影响全局速率的完整性。
	rows, err := read.Query(`SELECT id FROM nodes JOIN node_epochs ON node_id=id WHERE token_hash IS NOT NULL AND state='current'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		n.pendingRates[id] = rateQueue{}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           n,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	rates := time.NewTicker(rateInterval)
	defer rates.Stop()
	cleanup := func() {
		if _, err := db.Exec(`DELETE FROM commands WHERE created_at<=unixepoch()-90*86400`); err != nil {
			slog.Error("清理命令失败", "error", err)
		}
		if _, err := db.Exec(`DELETE FROM web_sessions WHERE expires_at<=unixepoch()`); err != nil {
			slog.Error("登录会话清理失败", "error", err)
		}
		if _, err := db.Exec(`DELETE FROM session_audits WHERE ended_at<?`, time.Now().Unix()-retention); err != nil {
			slog.Error("审计清理失败", "error", err)
		}
	}
	cleanup()
	for {
		select {
		case <-rates.C:
			if err := n.sampleRates(time.Now()); err != nil {
				slog.Error("保存实时速率失败", "error", err)
			}
		case err := <-done:
			return err
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			return srv.Shutdown(stop)
		case <-daily.C:
			cleanup()
		}
	}
}
