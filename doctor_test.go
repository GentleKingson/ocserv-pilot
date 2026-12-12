package main

import (
	"strings"
	"testing"
)

func TestDoctorJournal(t *testing.T) {
	// 构造字段只验证判定逻辑，现场需另验 sudo/PAM 的实际记录。
	pids := map[string]bool{"41": true}
	control := `{"_PID":"42","MESSAGE":"COMMAND=/usr/bin/true"}` + "\n"
	if err := journalResult(nil, pids, "42"); err == nil || !strings.Contains(err.Error(), "未验证") {
		t.Fatal("缺少拒绝对照时不可确认静默", err)
	}
	if err := journalResult([]byte(control+`{"_PID":"43","MESSAGE":"COMMAND=other"}`), pids, "42"); err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"pam_unix(sudo:session)", "COMMAND=collect"} {
		if journalResult([]byte(control+`{"_PID":"41","MESSAGE":"`+message+`"}`), pids, "42") == nil {
			t.Fatal("漏报采集日志", message)
		}
	}
}
