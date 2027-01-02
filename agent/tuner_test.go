package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

func TestTunerPreview(t *testing.T) {
	task := protocol.TunerTask{Step: "preview", Version: protocol.TunerRelease, Module: "ocserv", Mode: "balanced", Download: 500, Upload: 100, RTT: 160, Clients: 20}
	// v0.2.2 的 tuning.json 回放字段，另加一项超过预算的建议。
	var plan tunerPlan
	if err := json.Unmarshal([]byte(`{
		"mode":"balanced","budget":40265318,"cost":{"peak":0},
		"intent":{"module":"ocserv","apply_recommended":true,"download":500000000,"upload":100000000,"rtt":160000000,"clients":20},
		"decisions":[{"key":"auth","state":"blocked","reason":"protected policy"},
			{"key":"dpd","state":"keep","before":"90","candidate":"90","activation":"reload","risk":"medium"},
			{"key":"output-buffer","state":"blocked","before":"10","candidate":"500","cost":{"peak":41000000},"activation":"new-connection","risk":"medium"},
			{"key":"try-mtu-discovery","state":"change","before":"false","candidate":"true","activation":"new-connection","risk":"medium"}],
		"operations":[{"key":"try-mtu-discovery","before":"false","target":"true","activation":"new-connection","risk":"medium","recovery":"compare and restore"}]
	}`), &plan); err != nil {
		t.Fatal(err)
	}
	plan.Digest = strings.Repeat("b", 64)
	r := protocol.TunerReport{Recovery: true}
	if !plan.preview(task, &r) || !r.ValidFor(task) || len(r.Items) != 3 || r.Items[0].Key != "try-mtu-discovery" || r.Items[2].Peak != 41000000 || r.Peak != 0 {
		t.Fatal(r)
	}
	plan.Operations = plan.Operations[:0]
	if plan.preview(task, new(protocol.TunerReport)) {
		t.Fatal("缺失 operation 仍显示变更")
	}
	plan.Decisions = plan.Decisions[:3]
	r = protocol.TunerReport{Recovery: true}
	if !plan.preview(task, &r) || !r.ValidFor(task) || len(r.Items) != 2 || r.Items[1].State != "blocked" {
		t.Fatal(r)
	}
	task.RTT++
	if plan.preview(task, new(protocol.TunerReport)) {
		t.Fatal("采样输入不一致")
	}
	for _, module := range []string{"ocserv", "transport"} {
		task.Module = module
		args := tunerArgs(task)
		if !task.Valid() || !slices.Contains(args, "--dry-run") || !slices.Contains(args, "--recommended") || slices.Contains(args, "--quick") || slices.Contains(args, "--dedicated-host") != (module == "transport") {
			t.Fatal(args)
		}
	}
	task.Step = "apply"
	if task.Valid() {
		t.Fatal("接受了写入命令")
	}
}
