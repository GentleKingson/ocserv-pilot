package protocol

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
)

const BatchSize = 100
const MaxHeartbeatBytes = 4 << 20

var release = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.([1-9][0-9]*))?$`)

// NewerRelease 按 DEB 版本顺序比较，同一版本号的正式版高于所有 RC。
func NewerRelease(target, current string) bool {
	next := release.FindStringSubmatch(target)
	prev := release.FindStringSubmatch(strings.TrimPrefix(current, "v"))
	if next == nil || prev == nil {
		return false
	}
	for i := 1; i <= 4; i++ {
		if i == 4 && (next[i] == "" || prev[i] == "") {
			return prev[i] != ""
		}
		if next[i] != prev[i] {
			return len(next[i]) > len(prev[i]) || len(next[i]) == len(prev[i]) && next[i] > prev[i]
		}
	}
	return false
}

type Identity struct {
	NodeID  int64  `json:"node_id"`
	EpochID string `json:"epoch_id"`
}

type OnlineUser struct {
	ocserv.User
	SessionID string
	// 两者同时缺失表示本轮没有有效读数或旧 Agent 未上报。
	CountedUp, CountedDown *int64 `json:",omitempty"`
	UpRate, DownRate       float64
	RateValid              bool
}

type Clock struct{ Offset, RTT float64 }

func (c Clock) Warning() bool { return math.Abs(c.Offset)-c.RTT/2 > 30 }

type Heartbeat struct {
	Identity
	CanUpgrade bool     `json:",omitempty"`
	Ready      bool     `json:",omitempty"`
	Results    []Result `json:",omitempty"`
	NodeTime   int64
	Version    string
	Clock      *Clock
	// nil 表示本轮失败，空数组表示采集成功且无人在线。
	Online         []OnlineUser
	Partial        bool
	DetailsOmitted bool            `json:",omitempty"`
	Status, Bans   json.RawMessage `json:",omitempty"`
}

type HourKey struct {
	Username            string
	HourStart, Revision int64
}

type Hour struct {
	HourKey
	Upload, Download int64
}

type AuditKey struct {
	SessionID string
	Revision  int64
}

type Audit struct {
	AuditKey
	PID                                      int
	Username, Device, RemoteIP, IPv4, IPv6   string
	StartedAt                                *int64
	EndedAt                                  int64
	BaseUp, BaseDown, CountedUp, CountedDown int64
	Incomplete, CounterReset, Mismatch       bool
	Reason                                   string
	FinalUp, FinalDown, DiffUp, DiffDown     *int64
}

type Batch struct {
	Identity
	Hours  []Hour
	Audits []Audit
}

type Receipt struct {
	Identity
	Commands   []Command `json:",omitempty"`
	Confirmed  []string  `json:",omitempty"`
	ServerTime int64
	Hours      []HourKey
	Audits     []AuditKey
}

type Command struct {
	Identity
	ID      string
	Upgrade string `json:",omitempty"`
	Action  ocserv.Action
	TTL     int `json:"ttl_seconds"`
}

type Result struct{ ID, Code string }

func (r Result) Valid() bool {
	switch r.Code {
	case "success", "failed", "unknown", "expired", "rejected", "changed", "query_failed":
		return true
	}
	return false
}
