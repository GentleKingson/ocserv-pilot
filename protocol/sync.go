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

// NewerRelease 比较发布版本，同一版本号的正式版高于所有 RC。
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

const OcservRelease = "1.6.1-3"

// OcservSetup 只在新主机首次启动 ocserv 前上报，未安装时版本为空。
type OcservSetup struct {
	Platform, Arch, PackageVersion string
	InstallTarget                  string `json:",omitempty"`
	RunningID                      string `json:",omitempty"`
	State                          string `json:",omitempty"`
}

// ExpectedVersion 将批准的发行标签映射到本机包管理器报告的版本。
func (s OcservSetup) ExpectedVersion() string {
	if s.Arch != "amd64" && s.Arch != "arm64" {
		return ""
	}
	distro, version, _ := strings.Cut(s.Platform, " ")
	major, _, _ := strings.Cut(version, ".")
	switch {
	case distro == "debian" && (version == "12" || version == "13"):
		return OcservRelease + "~deb" + version
	case distro == "ubuntu" && (version == "22.04" || version == "24.04"):
		return OcservRelease + "~ubuntu" + version
	case (distro == "rocky" || distro == "almalinux") && (major == "9" || major == "10"):
		return OcservRelease + ".el" + major
	}
	return ""
}

type Heartbeat struct {
	Identity
	CanUpgrade bool     `json:",omitempty"`
	Ready      bool     `json:",omitempty"`
	Results    []Result `json:",omitempty"`
	NodeTime   int64
	Version    string
	Clock      *Clock
	Ocserv     *OcservSetup `json:",omitempty"`
	First      *FirstStatus `json:",omitempty"`
	Tuner      *TunerStatus `json:",omitempty"`
	// 待部署时不采集。其他情况下 nil 表示本轮失败，空数组表示采集成功且无人在线。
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
	ID            string
	Upgrade       string     `json:",omitempty"`
	InstallOcserv string     `json:",omitempty"`
	Configure     *Configure `json:",omitempty"`
	Tuner         *TunerTask `json:",omitempty"`
	Action        ocserv.Action
	TTL           int `json:"ttl_seconds"`
}

type Result struct {
	ID, Code string
	// 断网期间已进入正常采集时，包信息随回执补报，不把节点切回待部署。
	Installed *OcservSetup `json:",omitempty"`
	Report    *TunerReport `json:",omitempty"`
}

func (r Result) Valid() bool {
	switch r.Code {
	case "success", "failed", "unknown", "expired", "rejected", "changed", "query_failed",
		"signature_invalid", "recovery_missing", "tuner_busy", "tuner_failed", "tuner_invalid",
		"digest_mismatch", "existing_install", "dependency_failed", "download_failed",
		"invalid_config", "template_mismatch", "certificate_invalid", "passwd_invalid", "hook_invalid",
		"forwarding_disabled", "port_unavailable", "route_unavailable", "pool_conflict", "test_config_failed",
		"unit_changed", "preview_changed", "enable_failed", "start_restored", "start_unverified":
		return true
	}
	return false
}
