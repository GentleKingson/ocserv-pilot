package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/upgrade"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"github.com/google/uuid"
)

const defaultServerDB = "/var/lib/ocservpilot/server/server.db"

func DownloadUpgrade(version, installed string) error {
	return upgrade.Download("server", version, buildVersion, installed, defaultServerDB)
}

type serverUpdate struct {
	ID, Version, State, Notes string
}

func (n *Nodes) serverUpgrade(w http.ResponseWriter, r *http.Request) error {
	if n.upgradeBase == "" {
		http.Error(w, "自动升级要求使用 Server 发布包和默认数据库路径。", 409)
		return nil
	}
	action := r.PostForm.Get("action")
	var result serverUpdate
	switch action {
	case "status":
		file, err := os.Open(n.upgradeBase + ".result")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			defer file.Close()
			stat, err := file.Stat()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(io.LimitReader(file, 160))
			if err != nil {
				return err
			}
			fields := strings.Fields(string(data))
			if len(data) == 160 || len(fields) != 3 || uuid.Validate(fields[0]) != nil || !releaseTag.MatchString("v"+fields[1]) {
				return errors.New("中心升级回执格式错误")
			}
			result.ID, result.Version, result.State = fields[0], fields[1], fields[2]
			switch result.State {
			case "failed":
			case "running":
				if time.Since(stat.ModTime()) > 20*time.Minute {
					result.State = "unknown"
				}
			case "success":
				if result.Version != buildVersion {
					result.State = "unknown"
				}
			default:
				return errors.New("中心升级回执状态错误")
			}
		}
	case "notice", "check", "start":
		ctx := r.Context()
		if action == "notice" {
			// 先预留下一次检查，避免并发打开的标签页一起请求 GitHub。
			n.mu.Lock()
			result.Version = n.newStable
			due := !time.Now().Before(n.nextCheck)
			if due {
				n.nextCheck = time.Now().Add(30 * time.Minute)
			}
			n.mu.Unlock()
			if !due {
				break
			}
			// 页面跳转不应取消所有标签页共享的检查，githubReleases 自带 3 秒超时。
			ctx = context.WithoutCancel(ctx)
		}
		rc := action != "notice" && r.PostForm.Get("rc") == "1"
		releases, err := githubReleases(ctx, rc)
		if err != nil {
			slog.Warn("查询中心发布版本失败", "error", err)
			if action == "notice" {
				break
			}
			http.Error(w, "无法查询 GitHub Releases，请检查网络或稍后重试。", 502)
			return nil
		}
		var latest release
		for _, item := range releases {
			if item.Draft || !item.Immutable || !releaseTag.MatchString(item.Tag) || item.Prerelease != strings.Contains(item.Tag, "-rc.") || item.Prerelease && !rc {
				continue
			}
			if latest.Tag == "" || protocol.NewerRelease(item.Tag[1:], latest.Tag) {
				latest = item
			}
		}
		if latest.Tag == "" {
			if action == "notice" {
				break
			}
			http.Error(w, "未找到符合条件的不可变发布。", 409)
			return nil
		}
		result.Version, result.Notes = latest.Tag[1:], latest.Body
		result.State = "current"
		if protocol.NewerRelease(result.Version, buildVersion) {
			result.State = "available"
		}
		if !rc {
			n.mu.Lock()
			n.newStable = ""
			if result.State == "available" {
				n.newStable = result.Version
			}
			n.nextCheck = time.Now().Add(6 * time.Hour)
			if action == "notice" {
				result = serverUpdate{Version: n.newStable}
			}
			n.mu.Unlock()
		}
		if action == "start" {
			if result.State != "available" || result.Version != r.PostForm.Get("version") {
				http.Error(w, "版本已变化，请重新检查更新。", 409)
				return nil
			}
			result.ID = uuid.NewString()
			if err := startUpgrade(n.upgradeBase+".sock", result.ID, result.Version); err != nil {
				slog.Error("中心升级未确认", "error", err)
				http.Error(w, "未确认升级请求，请检查是否已有任务以及 ocservpilot-server-upgrade.socket 状态。", 503)
				return nil
			}
			result.State = "running"
		}
	default:
		return badInput
	}
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(result)
}

// 只等待独立服务取得安装锁并写入任务 ID，不在 HTTP 请求内等待停服。
func startUpgrade(socket, id, version string) error {
	conn, err := net.DialTimeout("unix", socket, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(conn, "%s %s\n", id, version); err != nil {
		return err
	}
	var reply [len("accepted\n")]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if string(reply[:]) != "accepted\n" {
		return errors.New("升级服务拒绝请求")
	}
	return nil
}
