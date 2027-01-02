package server

import (
	"strings"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

type tunerView struct {
	Task    protocol.TunerTask
	Report  *protocol.TunerReport
	Created int64
	Code    string
	Ready   bool
	commandOutcome
}

func (v tunerView) Busy() bool { return v.Code == "pending" || v.Code == "sent" }

func (v tunerView) Groups() []struct {
	Title string
	Items []protocol.TunerItem
} {
	groups := []struct {
		Title string
		Items []protocol.TunerItem
	}{{Title: "将修改"}, {Title: "保持原值"}, {Title: "预算不足或不支持"}}
	for _, item := range v.Report.Items {
		index := 2
		switch item.State {
		case "change":
			index = 0
		case "keep", "skip":
			index = 1
		}
		groups[index].Items = append(groups[index].Items, item)
	}
	return groups
}

func tunerAction(t protocol.TunerTask) string {
	switch t.Step {
	case "install":
		return "安装 Tuner " + t.Version
	case "diagnose":
		return "快速诊断"
	case "preview":
		return tunerLabel(t.Module) + "预览 · " + tunerLabel(t.Mode)
	}
	return ""
}

var tunerLabels = map[string]string{
	"ocserv": "服务调优", "transport": "整机网络", "balanced": "均衡", "latency": "延迟优先", "throughput": "吞吐优先", "stability": "稳定优先",
	"OCS-001": "DTLS 不可用或已回退", "CFG-001": "配置路径冲突", "CFG-002": "MTU 探测依赖 DPD", "VPS-001": "CPU 争用", "CPU-001": "工作进程负载过高",
	"NIC-001": "接收队列丢包", "CT-001": "连接跟踪表接近上限", "TCP-001": "TCP 重传率高", "UDP-001": "UDP 缓冲区丢包",
	"reload": "重载后", "runtime": "运行时", "new-connection": "新连接", "high": "高风险", "medium": "中风险",
	"server PMTU discovery": "探测路径 MTU", "download × queue time / MTU": "按下载带宽、排队时间和 MTU 估算", "per-flow BDP × coefficient": "按每条连接的带宽时延积估算",
	"DTLS burst window": "按 DTLS 突发窗口估算", "kernel supports BBR": "内核支持 BBR", "enable TCP blackhole MTU probing": "探测 TCP 路径 MTU 黑洞",
	"insufficient evidence": "采样依据不足", "requires DPD": "需先启用 DPD", "inactive or ambiguous service": "服务未运行或实例不明确", "current value unknown": "未读到当前值",
	"outside supported range": "超出支持范围", "vector prefix changed": "缓冲区下限或默认值变化", "CPU busy or missing CPU samples": "CPU 忙或采样不足",
	"unknown resource impact": "无法估算资源开销", "memory pressure or missing PSI samples": "内存压力高或缺少 PSI 样本",
}

func tunerLabel(value string) string {
	key, _, _ := strings.Cut(value, "; ")
	if label := tunerLabels[key]; label != "" {
		return label
	}
	if mode, ok := strings.CutSuffix(key, " server profile"); ok {
		return tunerLabels[mode] + "模式推荐值"
	}
	switch {
	case strings.HasPrefix(key, "peak "):
		return "峰值开销超出剩余预算"
	case strings.HasPrefix(key, "CPU quota unavailable"):
		return "无法读取 CPU 配额"
	case strings.HasPrefix(key, "memory headroom unavailable"):
		return "无法读取可用内存"
	}
	return value
}
