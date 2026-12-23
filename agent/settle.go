package agent

import (
	"database/sql"

	"github.com/GentleKingson/ocserv-pilot/ocserv"

	"github.com/google/uuid"
)

func (l *ledger) settle(e ocserv.Disconnect) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seen bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE event_id=?)`, e.EventID).Scan(&seen); err != nil {
		return err
	}
	if seen {
		return tx.Commit()
	}

	var id, device string
	var baseUp, baseDown, up, down int64
	var matches int
	var late, closed, unknownBase bool
	var start *int64
	if e.Duration != nil {
		start = new(e.OccurredAt - *e.Duration)
		// Hook 启动和取整的初始窗口为两秒。已结算记录也参与冲突判断。
		err = tx.QueryRow(`SELECT session_id,device,base_up,base_down,counted_up,counted_down,
            ended_at IS NOT NULL,event_id IS NOT NULL,incomplete AND ifindex=0,count(*) OVER ()
            FROM sessions WHERE pid=? AND username=? AND started_at BETWEEN ? AND ?`,
			e.PID, e.Username, *start-2, min(*start+2, e.OccurredAt)).Scan(&id, &device, &baseUp, &baseDown, &up, &down, &late, &closed, &unknownBase, &matches)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if matches == 0 {
			// 推算区间与已知连接重叠时，不能按未采样的短连接全额入账。
			var overlap bool
			err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions WHERE pid=? AND username=?
                AND started_at<=? AND (ended_at IS NULL OR ended_at>=?))`, e.PID, e.Username, e.OccurredAt, *start).Scan(&overlap)
			if err != nil {
				return err
			}
			if overlap {
				start = nil
			}
		}
	}
	reason := "disconnect"
	revision := 1
	switch {
	case start == nil || matches > 1 || matches == 1 && (device != e.Device || closed):
		// 无法唯一归属的事件独立审计，不占用在线身份。
		reason, start, unknownBase = "ambiguous", nil, true
	case matches == 0:
		reason = "short"
		// 同秒断开或首个完整快照前已结束的连接，无法确定启用前的流量。
		unknownBase = *start < l.since || *start == l.since && (l.firstSnapshot == nil || e.OccurredAt <= *l.firstSnapshot)
	case late:
		// 即使旧审计已确认清理，迟到校正仍使用原 session_id 的下一版本。
		reason, revision = "late", 2
	}
	if matches == 0 || start == nil {
		id = uuid.NewString()
		_, err = tx.Exec(`INSERT INTO sessions(session_id,pid,username,started_at,device,incomplete) VALUES(?,?,?,?,?,?)`,
			id, e.PID, e.Username, start, e.Device, unknownBase)
		if err != nil {
			return err
		}
	}
	var du, dd *int64
	mismatch := false
	if !unknownBase {
		du, dd = new(e.Upload-baseUp-up), new(e.Download-baseDown-down)
		mismatch = *du < -max(4096, up/100) || *dd < -max(4096, down/100)
		if err = credit(tx, e.Username, e.OccurredAt, max(0, *du), max(0, *dd)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE sessions SET ended_at=?,event_id=? WHERE session_id=?`, e.OccurredAt, e.EventID, id); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO session_audits(session_id,revision,ended_at,reason,final_up,final_down,diff_up,diff_down,mismatch)
        VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(session_id) DO UPDATE SET revision=excluded.revision,
        ended_at=excluded.ended_at,reason=excluded.reason,final_up=excluded.final_up,final_down=excluded.final_down,
        diff_up=excluded.diff_up,diff_down=excluded.diff_down,mismatch=excluded.mismatch`,
		id, revision, e.OccurredAt, reason, e.Upload, e.Download, du, dd, mismatch)
	if err != nil {
		return err
	}
	return tx.Commit()
}
