package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"golang.org/x/sys/unix"
)

func Run(ctx context.Context, db *sql.DB, cfg *Config) error {
	if ctx.Err() != nil {
		return nil
	}
	client, err := newReporter(db, cfg)
	if err != nil {
		return err
	}
	info, err := os.Lstat(ocserv.Spool)
	if err != nil {
		return err
	}
	if info.Sys().(*syscall.Stat_t).Uid != 0 || !ocserv.SafeSpoolMode(info.Mode()) {
		return errors.New("断线 Spool 权限错误")
	}
	l, err := startLedger(db, time.Now().Unix(), cfg.Bootstrap)
	if err != nil {
		return err
	}
	if err = client.recoverCommands(); err != nil {
		return err
	}
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	var spoolLog, sampleLog, probeLog errorWindow
	spool := time.NewTicker(2 * time.Second)
	defer spool.Stop()
	start := time.Now()
	samples := time.NewTicker(10 * time.Second)
	defer samples.Stop()
	beats := make(chan protocol.Heartbeat, 1)
	extra := make(chan protocol.Heartbeat, 1)
	refreshBans := make(chan struct{}, 1)
	resample := make(chan struct{}, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { client.heartbeats(ctx, beats, extra, refreshBans, resample) })
	var setup *protocol.OcservSetup
	var lastRecord installRecordData
	var nextProbe time.Time
	startService := sync.OnceFunc(func() { wg.Go(func() { collectService(ctx, extra, refreshBans) }) })
	if !l.waiting {
		startService()
	}
	cleanupDue := false
	sample := func(now time.Time) protocol.Heartbeat {
		var h protocol.Heartbeat
		if l.waiting {
			var record installRecordData
			var permitErr error
			if cfg.Bootstrap && client.canUpgrade {
				record, permitErr = client.installRecord()
				if errors.Is(permitErr, os.ErrNotExist) {
					permitErr = nil // 仅接入 Agent，没有一次性许可。
				}
			}
			if !now.Before(nextProbe) || record != lastRecord || permitErr != nil {
				current, probeErr := ProbeSetup(ctx)
				if probeErr != nil {
					probeLog.report("检查 ocserv 部署状态失败", probeErr)
					// 写包期间包数据库和单元可能暂时不一致。只保留系统信息，下一轮重查。
					if permitErr == nil && record.State == "installing" && setup != nil {
						h.Ocserv = &protocol.OcservSetup{Platform: setup.Platform, Arch: setup.Arch, State: "blocked"}
					}
					return h
				}
				setup = current
				if setup != nil && (permitErr != nil || record.State != "" && record.State != "revoked") {
					setup.State = "blocked"
					switch {
					case permitErr == nil && record.usable() && setup.PackageVersion == "":
						if _, permitErr = checkBlankHost(*setup); permitErr == nil {
							// 旧版卸载可能只撤下 sudoers。以服务账户查询实际授权，不执行命令。
							probe, cancel := context.WithTimeout(ctx, 3*time.Second)
							permitErr = exec.CommandContext(probe, "/usr/bin/sudo", "-n", "-l", "/usr/bin/ocpilot-agent", "privileged", "install-ocserv").Run()
							cancel()
							if permitErr == nil {
								setup.State, setup.InstallTarget = "", record.Version
							}
						}
					case permitErr == nil && record.State == "success" && setup.PackageVersion != "" && setup.PackageVersion == setup.ExpectedVersion():
						setup.State = "installed"
					}
				}
				probeLog.report("检查 ocserv 部署状态失败", permitErr)
				lastRecord = record
				nextProbe = now.Add(time.Minute)
			}
			if setup != nil {
				current := *setup
				h.Ocserv = &current
				return h
			}
		}
		users, err := SampleUsers(ctx)
		partial := err == ocserv.ErrPartialUsers
		if err == nil || partial && len(users) > 0 {
			h.Partial = partial
			err = l.recordSample(time.Now(), users, !partial)
			if err == nil {
				startService()
				h.Online = l.online
				// 采样过滤了已结算连接时，仍需保留旧快照的去重依据。
				if cleanupDue && !partial && len(users) == len(l.online) {
					cleanupDue = false
					if err := l.cleanupSessions(ocserv.Spool); err != nil {
						slog.Error("会话清理失败", "error", err)
					}
				}
			}
			for _, s := range users {
				if s.ReadErr != nil {
					h.Partial = true
					err = errors.Join(err, errors.New("接口计数读取失败"))
					break
				}
			}
		}
		if partial && err == nil {
			err = ocserv.ErrPartialUsers
		}
		sampleLog.report("在线采样异常", err)
		return h
	}
	pushSample := func(now time.Time) {
		h := sample(now)
		select {
		case <-beats:
		default:
		}
		beats <- h
	}
	spoolLog.report("断线消费异常", l.drain(ocserv.Spool, 0))
	history := time.NewTicker(time.Minute)
	defer history.Stop()
	wg.Go(func() { client.history(ctx, history.C) })
	pushSample(start)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-spool.C:
			spoolLog.report("断线消费异常", l.drain(ocserv.Spool, 0))
		case <-daily.C:
			cleanupDue = true
			if _, err := db.Exec(`DELETE FROM commands WHERE confirmed=1 AND started_at<=unixepoch()-86400`); err != nil {
				slog.Error("命令清理失败", "error", err)
			}
		case <-resample:
			nextProbe = time.Time{}
			pushSample(time.Now())
		case now := <-samples.C:
			pushSample(now)
		}
	}
}

type errorWindow struct {
	last  time.Time
	count int
}

func (w *errorWindow) report(msg string, err error) {
	if err == nil {
		if w.count > 0 {
			slog.Info("已恢复", "source", msg, "suppressed", w.count)
		}
		*w = errorWindow{}
		return
	}
	if time.Since(w.last) < time.Minute {
		w.count++
		return
	}
	slog.Error(msg, "error", err, "suppressed", w.count)
	*w = errorWindow{last: time.Now()}
}

func (l *ledger) cleanupSessions(dir string) error {
	// 仅保护仍可能重放的事件，包括 Hook 尚未改名的临时文件。
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	ids := []string{}
	for _, file := range files {
		ext := filepath.Ext(file.Name())
		if ext == ".json" || ext == ".tmp" {
			ids = append(ids, strings.TrimSuffix(file.Name(), ext))
		}
	}
	pending, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = l.db.Exec(`DELETE FROM sessions WHERE ended_at IS NOT NULL AND event_id IS NOT NULL
 AND event_id NOT IN (SELECT value FROM json_each(?))
 AND NOT EXISTS (SELECT 1 FROM session_audits WHERE session_id=sessions.session_id)`, string(pending))
	return err
}

func (l *ledger) drain(dir string, owner uint32) error {
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var first error
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, f.Name())
		var e ocserv.Disconnect
		err := invalidEvent
		if f.Type().IsRegular() {
			e, err = readEvent(path, owner)
		}
		if errors.Is(err, invalidEvent) || errors.Is(err, syscall.ELOOP) {
			// 不覆盖已有隔离文件，改名失败时保留原件重试。
			if renameErr := unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, path+".bad", unix.RENAME_NOREPLACE); renameErr != nil {
				err = fmt.Errorf("%w，隔离 %q 失败: %w", err, f.Name(), renameErr)
			} else {
				err = fmt.Errorf("%w，已隔离 %q", err, f.Name())
			}
		} else if err == nil {
			err = l.settle(e)
		}
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

var invalidEvent = errors.New("断线文件无效")

func readEvent(path string, owner uint32) (ocserv.Disconnect, error) {
	var empty ocserv.Disconnect
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, fmt.Errorf("断线文件打开失败: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return empty, err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != owner || info.Mode().Perm()&0137 != 0 {
		return empty, fmt.Errorf("%w: 类型或权限错误", invalidEvent)
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return empty, fmt.Errorf("断线文件读取失败: %w", err)
	}
	if len(data) > 65536 {
		return empty, fmt.Errorf("%w: 超过 64 KiB", invalidEvent)
	}
	e, err := ocserv.ParseDisconnect(data)
	if err != nil {
		return empty, fmt.Errorf("%w: %w", invalidEvent, err)
	}
	if filepath.Base(path) != e.EventID+".json" {
		return empty, fmt.Errorf("%w: 文件名与事件不符", invalidEvent)
	}
	return e, nil
}
