package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func (c *reporter) recoverCommands() error {
	_, err := c.db.Exec(`UPDATE commands SET result='unknown' WHERE result IS NULL`)
	return err
}

func (c *reporter) results(h *protocol.Heartbeat) error {
	// 执行批次结束后仍为空的结果表示落盘失败，按未知回报，禁止重执行。
	rows, err := c.db.Query(`SELECT id,coalesce(result,'unknown') FROM commands
        WHERE node_id=? AND epoch_id=? AND confirmed=0 AND (result IS NOT NULL OR ?)
        ORDER BY rowid DESC LIMIT ?`, c.id.NodeID, c.id.EpochID, h.Ready, protocol.BatchSize)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r protocol.Result
		if err = rows.Scan(&r.ID, &r.Code); err != nil {
			return err
		}
		h.Results = append(h.Results, r)
	}
	return rows.Err()
}

func (c *reporter) confirmResults(sent []protocol.Result, ids []string) error {
	pending := make(map[string]string, len(sent))
	for _, r := range sent {
		pending[r.ID] = r.Code
	}
	for _, id := range ids {
		code, ok := pending[id]
		if !ok {
			return errors.New("命令确认身份不符")
		}
		delete(pending, id)
		if _, err := c.db.Exec(`UPDATE commands SET confirmed=1,result=? WHERE id=? AND coalesce(result,'unknown')=?`, code, id, code); err != nil {
			return err
		}
	}
	return nil
}

func (c *reporter) execute(ctx context.Context, start time.Time, cmd protocol.Command) error {
	id, err := uuid.Parse(cmd.ID)
	if err != nil || id == uuid.Nil || id.String() != cmd.ID || cmd.Identity != c.id {
		return errors.New("命令身份无效")
	}
	// 单条写入独立提交，退出或崩溃均不再领取同一 UUID 的执行权。
	res, err := c.db.ExecContext(ctx, `INSERT INTO commands(id,node_id,epoch_id) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, cmd.ID, c.id.NodeID, c.id.EpochID)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		_, err = c.db.Exec(`UPDATE commands SET confirmed=0 WHERE id=? AND node_id=? AND epoch_id=?`, cmd.ID, c.id.NodeID, c.id.EpochID)
		return err
	}
	code := "rejected"
	if cmd.Action.Valid() && cmd.TTL >= 1 && cmd.TTL <= 60 {
		code = invoke(ctx, start.Add(time.Duration(cmd.TTL)*time.Second), cmd.Action)
	}
	_, err = c.db.Exec(`UPDATE commands SET result=? WHERE id=?`, code, cmd.ID)
	return err
}

func invoke(parent context.Context, deadline time.Time, a ocserv.Action) string {
	now, err := ocserv.Monotonic()
	if err != nil {
		return "failed"
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return "expired"
	}
	data, err := json.Marshal(ocserv.Execution{Action: a, Deadline: now + int64(remaining)})
	if err != nil {
		return "failed"
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "/usr/bin/ocpilot-agent", "privileged", "execute")
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil || !(protocol.Result{Code: string(out)}).Valid() {
		return "unknown"
	}
	return string(out)
}
