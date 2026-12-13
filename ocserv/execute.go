package ocserv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type Action struct {
	Kind        string
	IP          string `json:",omitempty"`
	PID         int    `json:",omitempty"`
	Username    string `json:",omitempty"`
	ConnectedAt int64  `json:",omitempty"`
}

func (a Action) Valid() bool {
	switch a.Kind {
	case "reload":
		return a == (Action{Kind: "reload"})
	case "unban":
		ip, err := netip.ParseAddr(a.IP)
		return err == nil && ip.Zone() == "" && ip.String() == a.IP && a == (Action{Kind: "unban", IP: a.IP})
	case "disconnect":
		return a.PID > 0 && a.PID <= math.MaxInt32 && a.Username != "" && len(a.Username) <= 1024 && a.Username != "(none)" && a.ConnectedAt > 0 && a.IP == ""
	}
	return false
}

type Execution struct {
	Action
	Deadline int64
}

// sudo 两侧共享 Linux 单调时钟，截止读数仅用于本次本机调用。
func Monotonic() (int64, error) {
	var ts unix.Timespec
	err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return ts.Nano(), err
}

// 特权请求是扁平对象。逐键解码，拒绝重复、未知字段及尾随内容。
func decodeExecution(data []byte, req *Execution) bool {
	if !utf8.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	fields := map[string]any{"Kind": &req.Kind, "PID": &req.PID, "Username": &req.Username, "ConnectedAt": &req.ConnectedAt, "IP": &req.IP, "Deadline": &req.Deadline}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return false
		}
		delete(fields, key)
	}
	tok, err := d.Token()
	return err == nil && tok == json.Delim('}') && d.Decode(new(any)) == io.EOF && req.Valid()
}

func Execute() error {
	if os.Geteuid() != 0 {
		return errors.New("执行入口要求 root")
	}
	input := make(chan []byte, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(os.Stdin, 8193))
		if err != nil || len(data) > 8192 {
			data = nil
		}
		input <- data
	}()
	var req Execution
	select {
	case data := <-input:
		if !decodeExecution(data, &req) {
			return errors.New("执行请求无效")
		}
	case <-time.After(time.Second):
		return errors.New("执行请求超时")
	}
	now, err := Monotonic()
	if err != nil {
		return err
	}
	if req.Deadline <= now || req.Deadline-now > int64(time.Minute) {
		return errors.New("执行时限无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.Deadline-now))
	defer cancel()
	_, err = fmt.Fprint(os.Stdout, req.run(ctx))
	return err
}

func (a Action) matches(data []byte) (bool, error) {
	users, err := ParseUsers(data)
	if err != nil {
		return false, err
	}
	for _, u := range users {
		if u.PID == a.PID {
			return u.Username == a.Username && u.ConnectedAt == a.ConnectedAt, nil
		}
	}
	return false, nil
}

func (req Execution) run(ctx context.Context) string {
	var args []string
	switch req.Kind {
	case "reload":
		args = []string{"reload"}
	case "unban":
		args = []string{"unban", "ip", req.IP}
	case "disconnect":
		data, err := occtl(ctx, "--json", "show", "users")
		if ctx.Err() != nil {
			return "expired"
		}
		if err != nil {
			return "query_failed"
		}
		same, err := req.matches(data)
		if err != nil {
			return "query_failed"
		}
		if !same {
			return "changed"
		}
		args = []string{"disconnect", "id", strconv.Itoa(req.PID)}
	default:
		return "rejected"
	}
	now, err := Monotonic()
	if err != nil || now >= req.Deadline || ctx.Err() != nil {
		return "expired"
	}
	_, err = occtl(ctx, args...)
	if err == nil {
		return "success"
	}
	var exit *exec.ExitError
	if ctx.Err() != nil || errors.As(err, &exit) && !exit.Exited() {
		return "unknown"
	}
	return "failed"
}
