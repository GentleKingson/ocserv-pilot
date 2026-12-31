package ocserv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type User struct {
	PID         int               `json:"ID"`
	Username    string            `json:"Username"`
	State       string            `json:"State"`
	Device      string            `json:"Device"`
	ConnectedAt int64             `json:"raw_connected_at"`
	RemoteIP    string            `json:"Remote IP"`
	IPv4        string            `json:"IPv4"`
	Detail      *ConnectionDetail `json:",omitempty"`
}

func IPv4Address(value string) string {
	if ip, err := netip.ParseAddr(value); err == nil && ip.Is4() {
		return value
	}
	return ""
}

type ConnectionDetail struct {
	UserAgent, Group, VHost, MTU     string `json:",omitempty"`
	TLS, DTLS                        string `json:",omitempty"`
	CSTPCompression, DTLSCompression string `json:",omitempty"`
	LimitRX, LimitTX                 string `json:",omitempty"`
}

var rateUnit = regexp.MustCompile(`^[0-9]+(\.[0-9]+)? (bytes|[kKMG]B)/s(ec)?$`)

func (d ConnectionDetail) clean() ConnectionDetail {
	for _, s := range []*string{&d.UserAgent, &d.Group, &d.VHost, &d.TLS, &d.DTLS, &d.CSTPCompression, &d.DTLSCompression} {
		if len(*s) > 256 || !utf8.ValidString(*s) || strings.IndexFunc(*s, unicode.IsControl) >= 0 || *s == "(none)" {
			*s = ""
		}
	}
	if mtu, err := strconv.ParseUint(d.MTU, 10, 16); err != nil || mtu == 0 || len(d.MTU) > 5 {
		d.MTU = ""
	}
	for _, s := range []*string{&d.LimitRX, &d.LimitTX} {
		if len(*s) > 31 || !rateUnit.MatchString(*s) {
			*s = ""
		}
	}
	return d
}

func (d *ConnectionDetail) Valid() bool { return d == nil || d.clean() == *d }

// 旧版双向限速和接口累计字节都可能输出同名 TX，后者不能覆盖前者。
type legacyTX string

func (tx *legacyTX) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil && len(s) <= 31 && rateUnit.MatchString(s) {
		*tx = legacyTX(s)
	}
	return nil
}

func validDevice(s string) bool {
	return len(s) > 0 && len(s) < 16 && s != "." && s != ".." && !strings.ContainsAny(s, "/:\x00 \t\n\v\f\r") && utf8.ValidString(s)
}

var ErrPartialUsers = errors.New("已跳过未知连接状态")

func decodeUsers(data []byte) ([]User, error) {
	var input []struct {
		User
		Detail          json.RawMessage
		UserAgent       json.RawMessage `json:"User-Agent"`
		Group           json.RawMessage `json:"Groupname"`
		VHost           json.RawMessage `json:"vhost"`
		MTU             json.RawMessage
		TLS             json.RawMessage `json:"TLS ciphersuite"`
		DTLS            json.RawMessage `json:"DTLS cipher"`
		CSTPCompression json.RawMessage `json:"CSTP compression"`
		DTLSCompression json.RawMessage `json:"DTLS compression"`
		LimitRX         json.RawMessage `json:"Limit RX"`
		LimitTX         json.RawMessage `json:"Limit TX"`
		TX              legacyTX
	}
	if !utf8.Valid(data) || json.Unmarshal(data, &input) != nil || input == nil {
		return nil, errors.New("occtl 用户列表无效")
	}
	// 可选字段类型异常时只舍弃该字段，不能丢失整轮采样。
	text := func(raw json.RawMessage) string {
		var s string
		if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}
	rows := make([]User, len(input))
	for i, r := range input {
		rows[i] = r.User
		rows[i].RemoteIP = IPv4Address(r.RemoteIP)
		rows[i].IPv4 = IPv4Address(r.IPv4)
		if r.State != "connected" {
			continue
		}
		d := ConnectionDetail{
			UserAgent: text(r.UserAgent), Group: text(r.Group), VHost: text(r.VHost), MTU: text(r.MTU),
			TLS: text(r.TLS), DTLS: text(r.DTLS), CSTPCompression: text(r.CSTPCompression), DTLSCompression: text(r.DTLSCompression),
			LimitRX: text(r.LimitRX), LimitTX: text(r.LimitTX),
		}.clean()
		if d.LimitRX != "" && d.LimitTX == "" {
			d.LimitTX = string(r.TX)
		}
		if d == (ConnectionDetail{}) && r.Detail != nil { // 特权入口已筛选的输出。
			if json.Unmarshal(r.Detail, &d) != nil || !d.Valid() {
				continue
			}
		}
		if d != (ConnectionDetail{}) {
			rows[i].Detail = &d
		}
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

// BanRows 同时用于特权采集和中心接收旧 Agent 的快照。保留坏记录供中心统计，
// 只含 IPv6 的有效列表仍须编码成 []，以清除上一轮的解封目标。
func BanRows(data []byte) ([]json.RawMessage, error) {
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil || rows == nil {
		return nil, errors.New("occtl 封禁列表无效")
	}
	filtered := rows[:0]
	for _, row := range rows {
		var entry struct{ IP string }
		if json.Unmarshal(row, &entry) == nil {
			if ip, err := netip.ParseAddr(entry.IP); err == nil && ip.Is6() {
				continue
			}
		}
		filtered = append(filtered, row)
	}
	return filtered, nil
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
	if action == "bans" {
		rows, err := BanRows(data)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(rows)
	}
	data = bytes.TrimSpace(data)
	if !json.Valid(data) || data[0] != '{' {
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
