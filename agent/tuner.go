package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"golang.org/x/sys/unix"
)

const tunerPermit = "/etc/ocservpilot/ocserv-tuner.json"

type tunerRequest struct {
	protocol.Identity
	ID       string
	Deadline int64
	Action   protocol.TunerTask
}

func tunerStatus(node int64, server string) (*protocol.TunerStatus, error) {
	var permit struct {
		NodeID                      int64  `json:"node_id"`
		Server                      string `json:"server"`
		Install, Service, Dedicated bool
	}
	if err := readInstallFile(tunerPermit, &permit); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var cfg struct {
		Config
		Database string `json:"database"`
	}
	if err := readInstallFile("/etc/ocservpilot/agent.json", &cfg); err != nil {
		return nil, err
	}
	if cfg.NodeID <= 0 || cfg.NodeID != permit.NodeID || cfg.Server == "" || cfg.Server != permit.Server ||
		node != 0 && node != cfg.NodeID || server != "" && server != strings.TrimSuffix(cfg.Server, "/") ||
		!permit.Service && (!permit.Install || permit.Dedicated) {
		return nil, errors.New("调优许可与中心、节点或授权范围不符")
	}
	if os.Geteuid() == 0 {
		if _, err := os.Lstat("/etc/sudoers.d/ocservpilot-tuner"); err != nil {
			return nil, err
		}
	}
	s := &protocol.TunerStatus{Install: permit.Install, Service: permit.Service, Dedicated: permit.Dedicated}
	if _, err := os.Lstat(tunerBinary); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	s.Present = true
	// 心跳只检查文件是否齐全。执行时由 root 核对文件摘要和 systemd 已加载的参数。
	for _, file := range tunerFiles[1:] {
		if _, err := os.Lstat(file.path); err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
				return s, nil
			}
			return nil, err
		}
	}
	s.RecoveryFiles = true
	return s, nil
}

func CheckTunerPolicy(ctx context.Context, enabled bool) error {
	s, err := tunerStatus(0, "")
	if err != nil || enabled != (s != nil) {
		return errors.Join(errors.New("请核对调优许可与 ocservpilot-tuner 授权"), err)
	}
	if s == nil || !s.Present && s.Install {
		return nil
	}
	if err := checkTuner(ctx); err != nil {
		return fmt.Errorf("请核对 ocserv-tuner %s: %w", protocol.TunerRelease, err)
	}
	if err := checkTunerRecovery(ctx); err != nil {
		return fmt.Errorf("Tuner 恢复保护未就绪，仅可诊断: %w", err)
	}
	return nil
}

func TunerOcserv(ctx context.Context) error {
	var r tunerRequest
	if err := readPrivilegedRequest("调优", &r); err != nil {
		return err
	}
	if r.NodeID <= 0 || !validConfigureID(r.ID) || !validConfigureID(r.EpochID) || !r.Action.Valid() {
		return errors.New("调优请求无效")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	result := protocol.Result{ID: r.ID}
	code, err := r.run(ctx, &result)
	if err != nil {
		slog.Error("Tuner 任务失败", "id", r.ID, "error", err)
	}
	result.Code = code
	return json.NewEncoder(os.Stdout).Encode(result)
}

func (r tunerRequest) run(ctx context.Context, result *protocol.Result) (string, error) {
	dir, err := os.Open("/etc/ocservpilot")
	if err != nil {
		return "rejected", err
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return "tuner_busy", err
	}
	s, err := tunerStatus(r.NodeID, "")
	t := r.Action
	if err != nil || !s.Allows(t.Step, t.Module) {
		return "rejected", err
	}
	now, err := ocserv.Monotonic()
	if err != nil || r.Deadline <= now || r.Deadline-now > int64(time.Minute) {
		return "expired", err
	}
	if t.Step == "install" {
		return installTuner(ctx)
	}
	if err := checkTuner(ctx); err != nil {
		return "tuner_invalid", err
	}
	var status struct {
		Snapshot struct{ Instances []struct{ Active bool } }
	}
	warning, err := tunerJSON(ctx, &status, "status")
	if err != nil {
		return "tuner_failed", err
	}
	recoveryErr := checkTunerRecovery(ctx)
	report := protocol.TunerReport{Recovery: recoveryErr == nil, Warning: warning}
	if t.Step == "diagnose" {
		var data struct {
			Findings []struct{ ID string }
			Missing  []string
		}
		warn, err := tunerJSON(ctx, &data, "diagnose", "--quick")
		if err != nil || data.Findings == nil || data.Missing == nil {
			return "tuner_failed", err
		}
		report.Warning = warning || warn
		for _, instance := range status.Snapshot.Instances {
			if instance.Active {
				report.Active++
			}
		}
		for _, finding := range data.Findings {
			if !slices.Contains(report.Findings, finding.ID) {
				report.Findings = append(report.Findings, finding.ID)
			}
		}
		report.Missing = len(data.Missing)
	} else {
		if recoveryErr != nil {
			return "recovery_missing", recoveryErr
		}
		if warning {
			return "tuner_busy", nil
		}
		var plan tunerPlan
		warn, err := tunerJSON(ctx, &plan, tunerArgs(t)...)
		if err != nil || warn || !plan.preview(t, &report) {
			return "tuner_failed", err
		}
	}
	if !report.ValidFor(t) {
		return "tuner_failed", errors.New("Tuner 报告字段无效")
	}
	result.Report = &report
	return "success", nil
}

func tunerArgs(t protocol.TunerTask) []string {
	args := []string{"apply", "--dry-run", "--recommended", "--module", t.Module, "--mode", t.Mode,
		"--download", strconv.Itoa(t.Download) + "Mbps", "--upload", strconv.Itoa(t.Upload) + "Mbps",
		"--rtt", strconv.Itoa(t.RTT) + "ms", "--clients", strconv.Itoa(t.Clients)}
	if t.Module == "transport" {
		args = append(args, "--dedicated-host")
	}
	return args
}

// Tuner 原始 JSON 可能含连接和配置细节。只解码所需字段，不转发原文或 stderr。
func tunerJSON(ctx context.Context, data any, args ...string) (bool, error) {
	cmd := firstCommand(ctx, tunerBinary, append(args, "--service", "ocserv.service", "--json", "--lang", "en")...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	pipe.Close()
	if err = errors.Join(err, cmd.Wait()); err != nil {
		return false, err
	}
	var env struct {
		Schema           int    `json:"schema_version"`
		Version          string `json:"tool_version"`
		Command, Status  string
		Warnings, Errors []string
		Data             json.RawMessage
	}
	if len(raw) > limit || json.Unmarshal(raw, &env) != nil || env.Schema != 1 || env.Version != protocol.TunerRelease || env.Command != args[0] || env.Status != "success" || len(env.Errors) > 0 || len(env.Data) == 0 || env.Data[0] != '{' || json.Unmarshal(env.Data, data) != nil {
		return false, errors.New("Tuner 输出无效或超限")
	}
	return len(env.Warnings) > 0, nil
}

type tunerPlan struct {
	Digest, Mode string
	Budget       *int64
	Cost         struct{ Peak *int64 }
	Intent       struct {
		Module                         string
		Dedicated                      bool `json:"dedicated_host"`
		Recommended                    bool `json:"apply_recommended"`
		Download, Upload, RTT, Clients int64
	}
	Decisions []struct {
		protocol.TunerItem
		Cost struct{ Peak int64 }
	}
	Operations []struct{ Key, Before, Target, Activation, Risk, Recovery string }
}

func (p tunerPlan) preview(t protocol.TunerTask, report *protocol.TunerReport) bool {
	i := p.Intent
	if p.Budget == nil || p.Cost.Peak == nil || p.Operations == nil || p.Mode != t.Mode || i.Module != t.Module || !i.Recommended || i.Dedicated != (t.Module == "transport") ||
		i.Download != int64(t.Download)*1_000_000 || i.Upload != int64(t.Upload)*1_000_000 || i.RTT != int64(t.RTT)*int64(time.Millisecond) || i.Clients != int64(t.Clients) {
		return false
	}
	report.Budget, report.Peak, report.Digest = *p.Budget, *p.Cost.Peak, p.Digest
	// 先按 operations 顺序列出变更。忽略受保护字段与仅支持手动指定的参数。
	changes := make(map[string]protocol.TunerItem)
	for _, d := range p.Decisions {
		if d.State == "change" {
			d.Peak = d.Cost.Peak
			changes[d.Key] = d.TunerItem
		}
	}
	for _, op := range p.Operations {
		d, ok := changes[op.Key]
		if !ok || d.Before != op.Before || d.Candidate != op.Target || d.Activation != op.Activation || d.Risk != op.Risk || op.Recovery != "compare and restore" {
			return false
		}
		delete(changes, op.Key)
		report.Items = append(report.Items, d)
	}
	for _, d := range p.Decisions {
		if d.State != "change" && d.Module() == t.Module {
			// 预算缺失时原始原因可能附带本机采样路径和系统错误。
			d.Reason, _, _ = strings.Cut(d.Reason, ": ")
			d.Peak = d.Cost.Peak
			report.Items = append(report.Items, d.TunerItem)
		}
	}
	return len(changes) == 0
}
