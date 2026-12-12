package protocol

import (
	"encoding/json"
	"math"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
)

const BatchSize = 100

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
	Ready    bool     `json:",omitempty"`
	Results  []Result `json:",omitempty"`
	NodeTime int64
	Version  string
	Clock    *Clock
	// nil 表示本轮失败，空数组表示采集成功且无人在线。
	Online       []OnlineUser
	Partial      bool
	Status, Bans json.RawMessage `json:",omitempty"`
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
	ID        string
	Action    ocserv.Action
	ExpiresAt int64 `json:"-"`
	TTL       int   `json:"ttl_seconds"`
}

type Result struct{ ID, Code string }

func (r Result) Valid() bool {
	switch r.Code {
	case "success", "failed", "unknown", "expired", "rejected", "changed", "query_failed":
		return true
	}
	return false
}
