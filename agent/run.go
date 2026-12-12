package agent

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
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
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm() != 0770 {
		return errors.New("断线 Spool 权限错误")
	}
	l, err := startLedger(db, time.Now().Unix())
	if err != nil {
		return err
	}
	if err = client.recoverCommands(); err != nil {
		return err
	}
	daily := time.NewTicker(24 * time.Hour)
	defer daily.Stop()
	var spoolLog, sampleLog errorWindow
	spool := time.NewTicker(2 * time.Second)
	defer spool.Stop()
	samples := time.NewTicker(10 * time.Second)
	defer samples.Stop()
	beats := make(chan protocol.Heartbeat, 1)
	extra := make(chan protocol.Heartbeat, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { client.heartbeats(ctx, beats, extra) })
	wg.Go(func() { client.history(ctx) })
	wg.Go(func() { collectService(ctx, extra) })
	cleanupDue := false
	sample := func() {
		var h protocol.Heartbeat
		users, err := SampleUsers(ctx)
		if err == nil {
			err = l.sample(time.Now(), users)
			if err == nil {
				h.Online = l.online
				// 采样过滤了已结算连接时，仍需保留旧快照的去重依据。
				if cleanupDue && len(users) == len(l.online) {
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
		sampleLog.report("在线采样异常", err)
		select {
		case <-beats:
		default:
		}
		beats <- h
	}
	spoolLog.report("断线消费异常", l.drain(ocserv.Spool, 0))
	sample()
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
		case <-samples.C:
			sample()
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
	// 与 drain 串行。包括 Hook 尚未改名的临时文件在内，积压清空前整批保留。
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		return err
	}
	_, err = l.db.Exec(`DELETE FROM sessions WHERE ended_at IS NOT NULL AND event_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM session_audits WHERE session_id=sessions.session_id)`)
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
		e, err := readEvent(path, owner)
		if err == nil {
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

func readEvent(path string, owner uint32) (ocserv.Disconnect, error) {
	var empty ocserv.Disconnect
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, errors.New("断线文件打开失败")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != owner || info.Mode().Perm() != 0640 {
		return empty, errors.New("断线文件类型或权限错误")
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return empty, errors.New("断线文件读取失败或过大")
	}
	e, err := ocserv.ParseDisconnect(data)
	if err != nil {
		return empty, err
	}
	if filepath.Base(path) != e.EventID+".json" {
		return empty, errors.New("断线文件名与事件不符")
	}
	return e, nil
}
