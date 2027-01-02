package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/upgrade"
	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

const defaultAgentDB = "/var/lib/ocservpilot/agent/agent.db"

type upgradeRequest struct {
	ID, Version string
	Deadline    int64
}

func decodePackageRequest(data []byte, current string, now int64, install bool) (upgradeRequest, error) {
	var req upgradeRequest
	invalid := errors.New("升级请求无效")
	if install {
		invalid = errors.New("ocserv 首装请求无效")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return req, invalid
	}
	fields := map[string]any{"ID": &req.ID, "Version": &req.Version, "Deadline": &req.Deadline}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return req, invalid
		}
		delete(fields, key)
	}
	tok, err := d.Token()
	id, parseErr := uuid.Parse(req.ID)
	validVersion := protocol.NewerRelease(req.Version, current)
	if install {
		validVersion = req.Version == ocservRelease
	}
	if err != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		parseErr != nil || id == uuid.Nil || id.String() != req.ID || !validVersion ||
		req.Deadline <= now || req.Deadline-now > int64(time.Minute) {
		return req, invalid
	}
	return req, nil
}

// Upgrade 只等待固定名称的独立单元启动，不随 Agent 停服终止升级。
func Upgrade() error {
	return startPackageUnit(false)
}

func startPackageUnit(install bool) error {
	if os.Geteuid() != 0 {
		if install {
			return errors.New("ocserv 首装入口要求 root")
		}
		return errors.New("升级入口要求 root")
	}
	input := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 1025))
		if err != nil || len(data) > 1024 {
			data = nil
		}
		input <- data
	}()
	select {
	case data := <-input:
		now, err := ocserv.Monotonic()
		if err != nil {
			return err
		}
		req, err := decodePackageRequest(data, releaseVersion, now, install)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), min(10*time.Second, time.Duration(req.Deadline-now)))
		defer cancel()
		unit := "ocservpilot-agent-upgrade"
		args := []string{"/usr/share/ocservpilot-agent/upgrade-agent"}
		if install {
			if _, err := installPermit(req.ID); err != nil {
				return err
			}
			unit = "ocservpilot-ocserv-install"
			args = []string{"/usr/bin/ocpilot-agent", "ocserv-install-worker"}
		}
		args = append(args, req.ID, req.Version, strconv.FormatInt(req.Deadline, 10))
		cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", append([]string{"--collect", "--unit=" + unit, "--service-type=exec"}, args...)...)
		cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
		return cmd.Run()
	case <-time.After(time.Second):
		if install {
			return errors.New("ocserv 首装请求超时")
		}
		return errors.New("升级请求超时")
	}
}

// DownloadUpgrade 仅由 root 单元在私有临时目录调用。截止时间限制启动，下载另设总时限。
func DownloadUpgrade(version, deadline, installed string) error {
	until, err := strconv.ParseInt(deadline, 10, 64)
	now, clockErr := ocserv.Monotonic()
	if err != nil || clockErr != nil || until <= now || until-now > int64(time.Minute) {
		return errors.New("升级已过期")
	}
	return upgrade.Download("agent", version, releaseVersion, installed, defaultAgentDB)
}
