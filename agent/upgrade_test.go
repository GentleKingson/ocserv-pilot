package agent

import (
	"strings"
	"testing"
)

func TestUpgradeRequest(t *testing.T) {
	const body = `{"ID":"bc42b574-9bc4-468a-b709-1908b0baca16","Version":"1.2.3","Deadline":60000000001}`
	if _, err := decodeUpgrade([]byte(body), "1.2.3-rc.1", 1); err != nil {
		t.Fatal(err)
	}
	versions := []string{"1.2.2", "1.2.3-rc.9", "1.2.3-rc.10", "1.2.3", "1.3.0-rc.1", "2.0.0"}
	for i, current := range versions {
		for j, target := range versions {
			request := strings.Replace(body, "1.2.3", target, 1)
			if _, err := decodeUpgrade([]byte(request), current, 1); (err == nil) != (j > i) {
				t.Errorf("升级判断错误 %s → %s: %v", current, target, err)
			}
		}
	}
	for _, bad := range []string{
		body + `{}`, strings.Replace(body, `"ID"`, `"id"`, 1),
		strings.Replace(body, "1.2.3", "1.2.3-rc.0", 1),
		strings.Replace(body, "1.2.3", "1.2.3-rc.01", 1),
		strings.Replace(body, "bc42b574-", "bc42b574", 1),
		strings.Replace(body, "1.2.3", "1.2.3/../install", 1),
		strings.Replace(body, "1.2.3", "1.2.2", 1),
		strings.Replace(body, "60000000001", "60000000002", 1),
		strings.Replace(body, "60000000001", "1", 1),
		strings.Replace(body, "{", `{"Version":"1.2.4",`, 1),
		strings.Replace(body, "{", `{"URL":"https://example.org",`, 1),
	} {
		if _, err := decodeUpgrade([]byte(bad), "1.2.2", 1); err == nil {
			t.Errorf("误接受 %s", bad)
		}
	}
}
