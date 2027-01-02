package protocol

import (
	"encoding/hex"
	"slices"
)

const TunerRelease = "v0.2.2"

// TunerStatus 仅声明本机授权和安装状态，不把一次预览当作写许可。
type TunerStatus struct {
	Install, Service, Dedicated bool
	Present, RecoveryFiles      bool
	RunningID                   string `json:",omitempty"`
}

type TunerTask struct {
	Step, Version                  string
	Module, Mode                   string
	Download, Upload, RTT, Clients int
}

func (t TunerTask) Valid() bool {
	if t.Version != TunerRelease {
		return false
	}
	switch t.Step {
	case "install", "diagnose":
		return t == (TunerTask{Step: t.Step, Version: TunerRelease})
	case "preview":
		return (t.Module == "ocserv" || t.Module == "transport") &&
			slices.Contains([]string{"balanced", "throughput", "latency", "stability"}, t.Mode) &&
			t.Download > 0 && t.Download <= 1_000_000 && t.Upload > 0 && t.Upload <= 1_000_000 &&
			t.RTT > 0 && t.RTT <= 60_000 && t.Clients > 0 && t.Clients <= 1_000_000
	}
	return false
}

func (s *TunerStatus) Allows(step, module string) bool {
	if s == nil || s.RunningID != "" {
		return false
	}
	if step == "install" {
		return s.Install
	}
	return s.Service && s.Present && (step == "diagnose" || step == "preview" && s.RecoveryFiles && (module == "ocserv" || module == "transport" && s.Dedicated))
}

// 仅传递白名单参数，禁止附带 Tuner 的原始快照、命令行和配置路径。
type TunerItem struct {
	Key, Before, Candidate, State, Reason, Activation, Risk string
	Peak                                                    int64
}

func (i TunerItem) Module() string {
	switch i.Key {
	case "dpd", "mobile-dpd", "switch-to-tcp-timeout", "try-mtu-discovery", "output-buffer":
		return "ocserv"
	case "net.ipv4.tcp_rmem", "net.ipv4.tcp_wmem", "net.core.rmem_max", "net.core.wmem_max", "net.ipv4.tcp_congestion_control", "net.ipv4.tcp_mtu_probing":
		return "transport"
	}
	return ""
}

type TunerReport struct {
	Recovery, Warning bool
	Active, Missing   int
	Findings          []string `json:",omitempty"`
	Digest            string   `json:",omitempty"`
	Budget, Peak      int64
	Items             []TunerItem `json:",omitempty"`
}

func (r Result) ValidTunerResult(t TunerTask) bool {
	if r.Installed != nil || (r.Report != nil) != (r.Code == "success" && t.Step != "install") {
		return false
	}
	return r.Report == nil || r.Report.ValidFor(t)
}

func (r TunerReport) ValidFor(t TunerTask) bool {
	if t.Step == "diagnose" {
		if r.Digest != "" || r.Budget != 0 || r.Peak != 0 || len(r.Items) != 0 || r.Active < 0 || r.Missing < 0 || len(r.Findings) > 9 {
			return false
		}
		for _, id := range r.Findings {
			switch id {
			case "OCS-001", "CFG-001", "CFG-002", "VPS-001", "CPU-001", "NIC-001", "CT-001", "TCP-001", "UDP-001":
			default:
				return false
			}
		}
		return true
	}
	if t.Step != "preview" || !r.Recovery || r.Warning || len(r.Findings) != 0 || len(r.Digest) != 64 || r.Peak < 0 || r.Peak > r.Budget || len(r.Items) == 0 || len(r.Items) > 6 {
		return false
	}
	if _, err := hex.DecodeString(r.Digest); err != nil {
		return false
	}
	remaining := r.Peak
	seen := make(map[string]bool)
	for _, item := range r.Items {
		if item.Module() != t.Module || seen[item.Key] || len(item.Before) > 128 || len(item.Candidate) > 128 || len(item.Reason) > 256 || item.Peak < 0 ||
			(item.Risk != "medium" && item.Risk != "high") || !slices.Contains([]string{"runtime", "reload", "new-connection"}, item.Activation) {
			return false
		}
		seen[item.Key] = true
		switch item.State {
		case "change":
			if item.Before == "" || item.Candidate == "" || item.Before == item.Candidate || item.Peak > remaining {
				return false
			}
			remaining -= item.Peak
		case "keep", "skip", "blocked", "unsupported":
		default:
			return false
		}
	}
	return remaining == 0
}
