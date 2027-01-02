package protocol

import (
	"net/netip"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// FirstConfig 只包含首启向导可编辑的字段。证书标识不是路径。
type FirstConfig struct {
	Domain, Certificate, Pool string
	Port, MaxClients, MaxSame int
	DNS, Routes               []string
	FullTunnel                bool
}

var certificateName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func (c FirstConfig) Valid() bool {
	if !certificateName.MatchString(c.Certificate) || len(c.Domain) > 253 || c.Port < 1 || c.Port > 65535 {
		return false
	}
	for _, label := range strings.Split(c.Domain, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	pool, err := netip.ParsePrefix(c.Pool)
	if err != nil || !pool.Addr().Is4() || pool != pool.Masked() || !pool.Addr().IsGlobalUnicast() || pool.Bits() > 29 ||
		c.MaxClients < 1 || c.MaxClients > (1<<(32-pool.Bits()))-3 || c.MaxSame < 1 || c.MaxSame > c.MaxClients {
		return false
	}
	if len(c.DNS) < 1 || len(c.DNS) > 4 || len(c.Routes) > 32 || c.FullTunnel != (len(c.Routes) == 0) {
		return false
	}
	for _, value := range c.DNS {
		ip, err := netip.ParseAddr(value)
		if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
			return false
		}
	}
	for _, value := range c.Routes {
		route, err := netip.ParsePrefix(value)
		if err != nil || !route.Addr().Is4() || route != route.Masked() || route.Bits() == 0 {
			return false
		}
	}
	return true
}

// 首启只引用节点已经预检的内容，自启只引用成功的首启任务。
type Configure struct {
	Step   string
	Ref    string       `json:",omitempty"`
	Config *FirstConfig `json:",omitempty"`
}

func (c Configure) Valid() bool {
	if c.Step == "preview" {
		return c.Ref == "" && c.Config != nil && c.Config.Valid()
	}
	id, err := uuid.Parse(c.Ref)
	return (c.Step == "start" || c.Step == "enable") && c.Config == nil && err == nil && id != uuid.Nil && id.String() == c.Ref
}

// FirstStatus 独立于仅在待部署期间存在的 OcservSetup。
type FirstStatus struct {
	State  string
	ID     string       `json:",omitempty"`
	Config *FirstConfig `json:",omitempty"`
	Exits  []string     `json:",omitempty"`
}

func (h Heartbeat) AllowsConfigure(step, ref string) bool {
	s := h.First
	if s == nil {
		return false
	}
	if step == "enable" {
		return h.Ocserv == nil && h.Online != nil && !h.Partial && s.State == "verified" && s.ID == ref
	}
	p := h.Ocserv
	return p != nil && p.State == "installed" && p.RunningID == "" && p.PackageVersion != "" && p.PackageVersion == p.ExpectedVersion() &&
		(step == "preview" && (s.State == "ready" || s.State == "preview") || step == "start" && s.State == "preview" && s.ID == ref)
}
