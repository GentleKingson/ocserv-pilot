package ocserv

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const Spool = "/var/spool/ocservpilot/disconnect"

func ParseDisconnect(data []byte) (Disconnect, error) {
	e := Disconnect{Upload: -1, Download: -1}
	if !utf8.Valid(data) || json.Unmarshal(data, &e) != nil || e.OccurredAt <= 0 || e.PID <= 0 || e.Username == "" || !validDevice(e.Device) ||
		e.Upload < 0 || e.Download < 0 || e.Duration != nil && (*e.Duration < 0 || *e.Duration > e.OccurredAt) {
		return Disconnect{}, errors.New("断线事件字段无效")
	}
	if id, err := uuid.Parse(e.EventID); err != nil || id.String() != e.EventID {
		return Disconnect{}, errors.New("断线事件 ID 无效")
	}
	return e, nil
}

type Disconnect struct {
	EventID    string `json:"event_id"`
	OccurredAt int64  `json:"occurred_at"`
	PID        int    `json:"pid"`
	Username   string `json:"username"`
	Device     string `json:"device"`
	Duration   *int64 `json:"duration_seconds,omitempty"`
	Upload     int64  `json:"upload_bytes"`
	Download   int64  `json:"download_bytes"`
}

func SafeSpoolMode(mode os.FileMode) bool {
	return mode.IsDir() && mode.Perm()&0077 == 0070 && mode&os.ModeSticky == 0
}

func Hook() {
	e, err := disconnectEvent()
	if err != nil {
		slog.Error("断线事件解析失败", "error", err)
		return
	}
	info, err := os.Lstat(Spool)
	if err != nil || !SafeSpoolMode(info.Mode()) || info.Sys().(*syscall.Stat_t).Uid != 0 || os.Geteuid() != 0 {
		slog.Error("断线 Spool 不可用或权限错误")
		return
	}
	if err := e.write(Spool, int(info.Sys().(*syscall.Stat_t).Gid)); err != nil {
		slog.Error("断线事件写入失败", "error", err)
	}
}

func disconnectEvent() (Disconnect, error) {
	e := Disconnect{OccurredAt: time.Now().Unix(), EventID: uuid.NewString(), Username: os.Getenv("USERNAME"), Device: os.Getenv("DEVICE")}
	pid, err := strconv.ParseUint(os.Getenv("ID"), 10, 31)
	if err != nil || pid == 0 || os.Getenv("REASON") != "disconnect" || e.Username == "" || !utf8.ValidString(e.Username) || !validDevice(e.Device) {
		return e, errors.New("身份字段无效")
	}
	e.PID = int(pid)
	if s, ok := os.LookupEnv("STATS_DURATION"); ok {
		duration, err := strconv.ParseUint(s, 10, 63)
		if err != nil || duration > uint64(e.OccurredAt) {
			return e, errors.New("STATS_DURATION 无效")
		}
		e.Duration = new(int64(duration))
	}
	in, errIn := strconv.ParseUint(os.Getenv("STATS_BYTES_IN"), 10, 63)
	out, errOut := strconv.ParseUint(os.Getenv("STATS_BYTES_OUT"), 10, 63)
	if errIn != nil || errOut != nil {
		return e, errors.New("字节计数无效")
	}
	e.Upload, e.Download = int64(in), int64(out)
	return e, nil
}

func (e Disconnect) write(dir string, gid int) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := e.EventID + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(f).Encode(e); err == nil {
		err = f.Chown(-1, gid)
	}
	if err == nil {
		err = f.Chmod(0640)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(tmp, e.EventID+".json")
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}
