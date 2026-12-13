package ocserv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"
)

type User struct {
	PID         int    `json:"ID"`
	Username    string `json:"Username"`
	State       string `json:"State"`
	Device      string `json:"Device"`
	ConnectedAt int64  `json:"raw_connected_at"`
	RemoteIP    string `json:"Remote IP"`
	IPv4        string `json:"IPv4"`
	IPv6        string `json:"IPv6"`
}

func validDevice(s string) bool {
	return len(s) > 0 && len(s) < 16 && s != "." && s != ".." && !strings.ContainsAny(s, "/:\x00 \t\n\v\f\r") && utf8.ValidString(s)
}

var ErrPartialUsers = errors.New("已跳过未知连接状态")

func decodeUsers(data []byte) ([]User, error) {
	var rows []User
	if !utf8.Valid(data) || json.Unmarshal(data, &rows) != nil || rows == nil {
		return nil, errors.New("occtl 用户列表无效")
	}
	return rows, nil
}

func ParseUsers(data []byte) ([]User, error) {
	rows, err := decodeUsers(data)
	if err != nil {
		return nil, err
	}
	online := rows[:0]
	seen := make(map[int]bool)
	for _, u := range rows {
		switch u.State {
		case "pre-auth", "authenticating", "auth failed":
			continue
		case "connected":
			if u.PID <= 0 || seen[u.PID] || u.Username == "" || u.Username == "(none)" || u.ConnectedAt <= 0 || !validDevice(u.Device) {
				return nil, errors.New("occtl 在线连接身份无效或重复")
			}
			seen[u.PID] = true
			online = append(online, u)
		case "":
			return nil, errors.New("occtl 缺少连接状态")
		default:
			err = ErrPartialUsers
		}
	}
	return online, err
}

// Collect 只接受一个以 EOF 结束的动作名，绝不转发调用方提供的参数。
func Collect() error {
	if os.Geteuid() != 0 {
		return errors.New("采集入口要求 root")
	}
	// stdin 可能一直不发 EOF，单次 CLI 超时后直接退出。
	request := make(chan string, 1)
	go func() {
		input, err := io.ReadAll(io.LimitReader(os.Stdin, 16))
		if err != nil || len(input) == 16 {
			request <- ""
			return
		}
		request <- strings.TrimSuffix(string(input), "\n")
	}()
	var action string
	select {
	case action = <-request:
	case <-time.After(time.Second):
		return errors.New("采集请求超时")
	}
	var args []string
	switch action {
	case "users", "status":
		args = []string{"--json", "show", action}
	case "bans":
		args = []string{"--json", "show", "ip", "bans"}
	default:
		return errors.New("采集动作无效")
	}
	data, err := occtl(context.Background(), args...)
	if err != nil {
		return err
	}
	if action == "users" {
		// 仅输出声明的字段，保留状态供 Agent 判断快照是否完整。
		users, err := decodeUsers(data)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(users)
	}
	data = bytes.TrimSpace(data)
	if !json.Valid(data) || (action == "status" && data[0] != '{') || (action == "bans" && data[0] != '[') {
		return errors.New("occtl 查询结果无效")
	}
	_, err = os.Stdout.Write(data)
	return err
}

// 两个路径均由系统管理员控制，不使用调用方的 PATH。
func OcctlPath() string {
	const primary = "/usr/bin/occtl"
	if _, err := os.Lstat(primary); errors.Is(err, os.ErrNotExist) {
		return "/usr/sbin/occtl"
	}
	return primary
}

func occtl(parent context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, OcctlPath(), args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/root"}
	return cmd.Output()
}
