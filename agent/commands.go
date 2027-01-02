package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func (c *reporter) recoverCommands() error {
	// root 可能已原子写完回执，而 Agent 在提交 SQLite 结果前退出。
	var completed any
	if c.canUpgrade {
		p, err := readConfigurePermit()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("恢复首启任务时无法核实回执", "error", err)
		} else if err == nil && p.NodeID == c.id.NodeID && p.Epoch == c.id.EpochID && strings.TrimSuffix(p.Server, "/") == c.server &&
			(p.State == "preview" || p.State == "started" || p.State == "enabled") {
			completed = p.ID
		}
	}
	_, err := c.db.Exec(`UPDATE commands SET result=CASE WHEN id=? AND node_id=? AND epoch_id=? THEN 'success' ELSE 'unknown' END
        WHERE result IS NULL`, completed, c.id.NodeID, c.id.EpochID)
	return err
}

func (c *reporter) finishUpgrade(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	id, code, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), " ")
	if !ok || uuid.Validate(id) != nil || code != "success" && code != "failed" {
		return errors.New("升级结果文件无效")
	}
	_, err = c.db.Exec(`UPDATE commands SET result=? WHERE id=? AND node_id=? AND epoch_id=? AND result='upgrading'`, code, id, c.id.NodeID, c.id.EpochID)
	return err
}

func (c *reporter) installRecord() (installRecordData, error) {
	p, err := readInstallRecord()
	if err == nil && (p.NodeID != c.id.NodeID || strings.TrimSuffix(p.Server, "/") != c.server) {
		err = errors.New("首装许可不属于当前中心或节点")
	}
	return p, err
}

// 先查临时服务，再读原子回执，避免把恰好结束的任务误判为中断。
func (c *reporter) finishInstall(h *protocol.Heartbeat) error {
	var id string
	err := c.db.QueryRow(`SELECT id FROM commands WHERE node_id=? AND epoch_id=? AND result='installing'`, c.id.NodeID, c.id.EpochID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "ocservpilot-ocserv-install.service", "-p", "ActiveState", "--value").Output()
	state := strings.TrimSpace(string(out))
	if err != nil || state == "" {
		h.Ready = false
		slog.Error("无法核实 ocserv 首装单元状态", "error", err)
		return nil
	}
	if state != "inactive" && state != "failed" {
		h.Ready = false
		if h.Ocserv != nil {
			h.Ocserv.InstallTarget, h.Ocserv.State, h.Ocserv.RunningID = "", "", id
		}
		return nil
	}
	code := "unknown"
	record, err := c.installRecord()
	if err != nil {
		slog.Error("读取 ocserv 首装回执失败", "error", err)
	} else if record.ID == id {
		switch record.State {
		case "success":
			code = "success"
		case "blocked":
			code = "existing_install"
		case "failed", "revoked": // 带原任务 ID 的撤销记录保留上次失败原因。
			code = "failed"
			switch record.Reason {
			case "digest_mismatch", "dependency_failed", "download_failed":
				code = record.Reason
			}
		}
	}
	_, err = c.db.Exec(`UPDATE commands SET result=? WHERE id=? AND result='installing'`, code, id)
	return err
}

func (c *reporter) results(h *protocol.Heartbeat) error {
	if h.Ready {
		if err := c.finishInstall(h); err != nil {
			return err
		}
	}
	if h.CanUpgrade && h.Ready {
		var pending bool
		if err := c.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM commands WHERE result='upgrading')`).Scan(&pending); err != nil {
			return err
		}
		if pending {
			if err := c.finishUpgrade("/var/lib/ocservpilot/upgrade-result"); err != nil {
				slog.Error("读取升级结果失败", "error", err)
			}
			if _, err := c.db.Exec(`UPDATE commands SET result='unknown' WHERE result='upgrading' AND started_at<=unixepoch()-900`); err != nil {
				return err
			}
		}
	}
	// 执行批次结束后仍为空的结果表示落盘失败，按未知回报，禁止重执行。
	rows, err := c.db.Query(`SELECT id,coalesce(result,'unknown'),tuner_report FROM commands
        WHERE node_id=? AND epoch_id=? AND confirmed=0 AND result IS NOT 'upgrading' AND result IS NOT 'installing' AND (result IS NOT NULL OR ?)
        ORDER BY rowid DESC LIMIT ?`, c.id.NodeID, c.id.EpochID, h.Ready, protocol.BatchSize)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r protocol.Result
		var report []byte
		if err = rows.Scan(&r.ID, &r.Code, &report); err != nil {
			return err
		}
		if report != nil {
			if err := json.Unmarshal(report, &r.Report); err != nil {
				return err
			}
		}
		h.Results = append(h.Results, r)
	}
	if err := rows.Err(); err != nil || h.Ocserv != nil || len(h.Results) == 0 || !h.CanUpgrade {
		return err
	}
	// 断网期间管理员可能已经启动服务，普通采样心跳不再带待部署信息。
	record, err := c.installRecord()
	if err != nil || record.State != "success" {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("读取 ocserv 首装回执失败", "error", err)
		}
		return nil
	}
	for i, result := range h.Results {
		if result.ID != record.ID || result.Code != "success" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		setup, err := probePackage(ctx, false)
		if err != nil {
			slog.Error("补报首装结果时无法核实包版本", "error", err)
		} else if setup.PackageVersion == setup.ExpectedVersion() {
			h.Results[i].Installed = setup
		}
		break
	}
	return nil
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
	var marker any
	if cmd.Upgrade != "" {
		marker = "upgrading"
	} else if cmd.InstallOcserv != "" {
		marker = "installing"
	}
	res, err := c.db.ExecContext(ctx, `INSERT INTO commands(id,node_id,epoch_id,result) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING`, cmd.ID, c.id.NodeID, c.id.EpochID, marker)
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
	var report *protocol.TunerReport
	if cmd.TTL >= 1 && cmd.TTL <= 60 && (marker == nil && cmd.Configure == nil && cmd.Tuner == nil || c.canUpgrade) {
		code, report = invoke(ctx, start.Add(time.Duration(cmd.TTL)*time.Second), cmd)
		if code == "upgrading" || code == "installing" {
			return nil // 独立服务写入结果，重启后仍按原 UUID 回报。
		}
	}
	var data *string
	if report != nil {
		raw, err := json.Marshal(report)
		if err != nil {
			return err
		}
		data = new(string(raw))
	}
	_, err = c.db.Exec(`UPDATE commands SET result=?,tuner_report=? WHERE id=?`, code, data, cmd.ID)
	return err
}

func invoke(parent context.Context, deadline time.Time, task protocol.Command) (string, *protocol.TunerReport) {
	now, err := ocserv.Monotonic()
	if err != nil {
		return "failed", nil
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return "expired", nil
	}
	verb := "execute"
	until := now + int64(remaining)
	var request any = ocserv.Execution{Action: task.Action, Deadline: until}
	if t := task.Tuner; t != nil {
		if task.Configure != nil || task.Upgrade != "" || task.InstallOcserv != "" || task.Action != (ocserv.Action{}) || !t.Valid() {
			return "rejected", nil
		}
		verb = "tuner-ocserv"
		request = tunerRequest{Identity: task.Identity, ID: task.ID, Deadline: until, Action: *t}
		deadline = time.Now().Add(125 * time.Second)
	} else if task.Configure != nil {
		if task.Upgrade != "" || task.InstallOcserv != "" || task.Action != (ocserv.Action{}) || !task.Configure.Valid() {
			return "rejected", nil
		}
		verb = "configure-ocserv"
		request = configureRequest{Identity: task.Identity, ID: task.ID, Deadline: until, Action: *task.Configure}
		deadline = time.Now().Add(40 * time.Second) // root 另按原始单调时限检查开始时间。
	} else if task.InstallOcserv != "" {
		if task.Upgrade != "" || task.Action != (ocserv.Action{}) || task.InstallOcserv != ocservRelease {
			return "rejected", nil
		}
		verb = "install-ocserv"
		request = upgradeRequest{ID: task.ID, Version: task.InstallOcserv, Deadline: until}
	} else if task.Upgrade != "" {
		if task.Action != (ocserv.Action{}) || !protocol.NewerRelease(task.Upgrade, releaseVersion) {
			return "rejected", nil
		}
		verb = "upgrade"
		request = upgradeRequest{ID: task.ID, Version: task.Upgrade, Deadline: until}
	} else if !task.Action.Valid() {
		return "rejected", nil
	}
	data, err := json.Marshal(request)
	if err != nil {
		return "failed", nil
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "/usr/bin/ocpilot-agent", "privileged", verb)
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = time.Second
	if task.Tuner != nil {
		cmd.Stderr = os.Stderr
	}
	out, err := cmd.Output()
	if t := task.Tuner; t != nil {
		var r protocol.Result
		if err != nil || json.Unmarshal(out, &r) != nil || r.ID != task.ID || !r.Valid() || !r.ValidTunerResult(*t) {
			slog.Error("无法核实 Tuner 任务结果", "id", task.ID, "error", err)
			return "unknown", nil
		}
		return r.Code, r.Report
	}
	if verb == "install-ocserv" {
		if err != nil {
			slog.Error("启动 ocserv 首装服务失败，等待核对回执", "error", err)
		}
		return "installing", nil
	}
	if verb == "upgrade" {
		if err != nil && ctx.Err() == nil {
			slog.Error("启动升级服务失败", "error", err)
			return "failed", nil
		}
		return "upgrading", nil
	}
	if err != nil || !(protocol.Result{Code: string(out)}).Valid() {
		return "unknown", nil
	}
	return string(out), nil
}
