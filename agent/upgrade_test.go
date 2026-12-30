package agent

import (
	"net/http"
	"strings"
	"testing"
)

func TestUpgradeRequest(t *testing.T) {
	const body = `{"ID":"bc42b574-9bc4-468a-b709-1908b0baca16","Version":"1.2.3","Deadline":60000000001}`
	if _, err := decodeUpgrade([]byte(body), "1.2.3-rc.1", 1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		body + `{}`, strings.Replace(body, `"ID"`, `"id"`, 1),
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

func TestUpgradeRelease(t *testing.T) {
	const release = `{"tag_name":"v1.2.3","immutable":true,"draft":false,"prerelease":false}`
	if !validUpgradeRelease([]byte(release), "v1.2.3") {
		t.Fatal("拒绝不可变正式版")
	}
	for _, bad := range []string{
		strings.Replace(release, "v1.2.3", "v1.2.4", 1),
		strings.Replace(release, "true", "false", 1),
		strings.Replace(release, "false", "true", 1),
		strings.Replace(release, "false}", "true}", 1),
		strings.Replace(release, "false}", "null}", 1),
	} {
		if validUpgradeRelease([]byte(bad), "v1.2.3") {
			t.Errorf("误接受 %s", bad)
		}
	}
	from, err := http.NewRequest("GET", "https://github.com/GentleKingson/ocserv-pilot/releases/download/v1.2.3/SHA256SUMS", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, url := range []string{
		"https://release-assets.githubusercontent.com/file",
		"http://release-assets.githubusercontent.com/file",
		"https://release-assets.githubusercontent.com.example.org/file",
		"https://user@release-assets.githubusercontent.com/file",
		"https://github.com/other/repo",
	} {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil || (upgradeRedirect(req, []*http.Request{from}) == nil) != (i == 0) {
			t.Errorf("重定向判断错误 %s", url)
		}
	}
}
