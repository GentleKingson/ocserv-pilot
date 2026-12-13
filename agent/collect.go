package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
)

type Sample struct {
	ocserv.User
	IfIndex          int64
	Upload, Download int64
	ReadErr          error
}

func collect(ctx context.Context, action string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", "/usr/local/bin/ocservpilot", "privileged", "collect")
	cmd.Stdin = strings.NewReader(action)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// SampleUsers 整轮失败时不更新在线状态；单接口失败只保留该连接的旧基线。
func SampleUsers(ctx context.Context) ([]Sample, error) {
	data, err := collect(ctx, "users")
	if err != nil {
		return nil, err
	}
	return samples(data, "/sys/class/net")
}

func samples(data []byte, netDir string) ([]Sample, error) {
	users, err := ocserv.ParseUsers(data)
	if err != nil && err != ocserv.ErrPartialUsers {
		return nil, err
	}
	result := make([]Sample, len(users))
	for i, user := range users {
		s := &result[i]
		s.User = user
		s.ReadErr = s.read(netDir)
	}
	return result, err
}

func (s *Sample) read(netDir string) error {
	// 固定同一接口目录，避免设备重建后拼接两代计数。
	dir, err := os.OpenRoot(netDir + "/" + s.Device)
	if err != nil {
		return err
	}
	defer dir.Close()
	read := func(name string) (int64, error) {
		data, err := dir.ReadFile(name)
		if err != nil {
			return 0, err
		}
		n, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 63)
		return int64(n), err
	}
	index, err := read("ifindex")
	if err != nil {
		return err
	}
	if index == 0 {
		return errors.New("ifindex 无效")
	}
	rx, err := read("statistics/rx_bytes")
	if err != nil {
		return err
	}
	tx, err := read("statistics/tx_bytes")
	if err != nil {
		return err
	}
	s.IfIndex, s.Upload, s.Download = index, rx, tx
	return nil
}
