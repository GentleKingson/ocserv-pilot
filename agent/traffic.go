package agent

import (
	"database/sql"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

// 一个 Agent 库只属于一个世代。起点在首次消费积压文件前固定。
type ledger struct {
	db            *sql.DB
	since         int64
	firstSnapshot *int64
	waiting       bool
	last          map[string]time.Time
	online        []protocol.OnlineUser
}

func startLedger(db *sql.DB, now int64, bootstrap bool) (*ledger, error) {
	l := &ledger{db: db}
	// 仅在本世代首次启动时读取接入选择。之后即使停服或卸包也不重置。
	err := db.QueryRow(`UPDATE meta SET accounting_since=coalesce(accounting_since,?),
        waiting_for_ocserv=CASE WHEN accounting_since IS NULL THEN ? ELSE waiting_for_ocserv END
        RETURNING accounting_since,first_snapshot_at,waiting_for_ocserv`, now, bootstrap).Scan(&l.since, &l.firstSnapshot, &l.waiting)
	return l, err
}

func credit(tx *sql.Tx, user string, at, up, down int64) error {
	if up == 0 && down == 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO traffic_hourly(username,hour_start,upload_bytes,download_bytes,revision)
        VALUES(?,?,?,?,1) ON CONFLICT(username,hour_start) DO UPDATE SET
        upload_bytes=upload_bytes+excluded.upload_bytes, download_bytes=download_bytes+excluded.download_bytes,
        revision=revision+1`, user, at-at%3600, up, down)
	return err
}

func (l *ledger) sample(now time.Time, users []Sample) error {
	return l.recordSample(now, users, true)
}

// 不完整快照只更新已识别的连接，不能据此推断其余连接已消失。
func (l *ledger) recordSample(now time.Time, users []Sample, complete bool) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now.Unix()
	if complete {
		if _, err = tx.Exec(`UPDATE sessions SET missing=missing+1, missing_since=coalesce(missing_since,?) WHERE ended_at IS NULL`, at); err != nil {
			return err
		}
	}
	online := make([]protocol.OnlineUser, 0, len(users))
	last := make(map[string]time.Time, len(users))
	for _, s := range users {
		var id, device string
		var idx, up, down int64
		var incomplete, ended bool
		err := tx.QueryRow(`SELECT session_id,device,ifindex,last_up,last_down,incomplete,ended_at IS NOT NULL
            FROM sessions WHERE pid=? AND username=? AND started_at=?`, s.PID, s.Username, s.ConnectedAt).
			Scan(&id, &device, &idx, &up, &down, &incomplete, &ended)
		if err == sql.ErrNoRows {
			// 先消费的短连接只有 Hook 推算起点，沿用结算的秒级窗口。
			var settled bool
			err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE pid=? AND username=? AND device=?
                AND started_at BETWEEN ? AND ? AND ended_at>=? AND event_id IS NOT NULL AND ifindex=0)`,
				s.PID, s.Username, s.Device, s.ConnectedAt-2, s.ConnectedAt+2, s.ConnectedAt).Scan(&settled)
			if err != nil {
				return err
			}
			if settled {
				continue
			}
			id = uuid.NewString()
			// 起点只有秒精度。完整快照已登记当时的旧连接，之后才出现的同秒连接从零计。
			incomplete = s.ConnectedAt < l.since || s.ConnectedAt == l.since && l.firstSnapshot == nil
			_, err = tx.Exec(`INSERT INTO sessions(session_id,pid,username,started_at,device,remote_ip,ipv4,incomplete)
                VALUES(?,?,?,?,?,?,?,?)`, id, s.PID, s.Username, s.ConnectedAt, s.Device, s.RemoteIP, s.IPv4, incomplete)
		}
		if err != nil {
			return err
		}
		if ended {
			continue
		}
		u := protocol.OnlineUser{User: s.User, SessionID: id}
		if s.ReadErr != nil {
			if _, err = tx.Exec(`UPDATE sessions SET missing=0,missing_since=NULL WHERE session_id=?`, id); err != nil {
				return err
			}
			last[id] = l.last[id]
		} else {
			first := idx == 0 && incomplete
			replaced := idx != 0 && (idx != s.IfIndex || device != s.Device)
			reset := replaced || s.Upload < up || s.Download < down
			du, dd := max(0, s.Upload-up), max(0, s.Download-down)
			if first || replaced {
				du, dd = 0, 0
			}
			if prev := l.last[id]; !prev.IsZero() && now.After(prev) && !reset {
				seconds := now.Sub(prev).Seconds()
				u.UpRate, u.DownRate, u.RateValid = float64(du)/seconds, float64(dd)/seconds, true
			}
			last[id] = now
			err = tx.QueryRow(`UPDATE sessions SET missing=0,missing_since=NULL,device=?,ifindex=?,last_up=?,last_down=?,
                base_up=CASE WHEN ? THEN ? ELSE base_up END,base_down=CASE WHEN ? THEN ? ELSE base_down END,
                counted_up=counted_up+?,counted_down=counted_down+?,counter_reset=counter_reset OR ? WHERE session_id=?
                RETURNING counted_up,counted_down`,
				s.Device, s.IfIndex, s.Upload, s.Download, first, s.Upload, first, s.Download, du, dd, reset, id).
				Scan(&u.CountedUp, &u.CountedDown)
			if err != nil {
				return err
			}
			if err = credit(tx, s.Username, at, du, dd); err != nil {
				return err
			}
		}
		online = append(online, u)
	}
	if complete {
		if _, err = tx.Exec(`INSERT INTO session_audits(session_id,revision,ended_at,reason)
        SELECT session_id,1,missing_since,'missing' FROM sessions
        WHERE ended_at IS NULL AND missing>=3 AND missing_since<=?`, at-60); err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE sessions SET ended_at=missing_since WHERE ended_at IS NULL AND missing>=3 AND missing_since<=?`, at-60); err != nil {
			return err
		}
		if l.firstSnapshot == nil {
			if _, err = tx.Exec(`UPDATE meta SET first_snapshot_at=?`, at); err != nil {
				return err
			}
		}
	}
	// 即使只识别出部分连接，也已确认服务投入使用。失败的采集不能改变接入状态。
	started := l.waiting && (complete || len(users) > 0)
	if started {
		if _, err = tx.Exec(`UPDATE meta SET waiting_for_ocserv=0`); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if started {
		l.waiting = false
	}
	if complete && l.firstSnapshot == nil {
		l.firstSnapshot = &at
	}
	l.last, l.online = last, online
	return nil
}
