package upgrade

import (
	"net/http"
	"strings"
	"testing"
)

func TestPackageName(t *testing.T) {
	for _, tc := range []struct {
		role, version, current, installed, arch string
		rpm                                     bool
		want                                    string
	}{
		{"agent", "0.1.3-rc.2", "0.1.2", "0.1.2-1", "arm64", true, "ocservpilot-agent-0.1.3-0.rc.2.aarch64.rpm"},
		{"server", "0.1.3", "0.1.3-rc.2", "0.1.3-0.rc.2", "amd64", true, "ocservpilot-server-0.1.3-1.x86_64.rpm"},
		{"agent", "0.1.3-rc.2", "0.1.3-rc.1", "0.1.3~rc.1", "amd64", false, "ocservpilot-agent_0.1.3-rc.2_amd64.deb"},
		{"server", "0.1.3", "0.1.2", "0.1.2-2", "amd64", true, ""},
		{"agent", "0.1.3", "0.1.3-rc.2", "0.1.3-0.rc.1", "arm64", true, ""},
	} {
		got, err := packageName(tc.role, tc.version, tc.current, tc.installed, tc.arch, tc.rpm)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
}

func TestUpgradeRelease(t *testing.T) {
	const release = `{"tag_name":"v1.2.3","immutable":true,"draft":false,"prerelease":false}`
	if !validUpgradeRelease([]byte(release), "v1.2.3") {
		t.Fatal("拒绝不可变正式版")
	}
	const tag = "v1.2.3-rc.1"
	rc := strings.Replace(release, "v1.2.3", tag, 1)
	if validUpgradeRelease([]byte(rc), tag) || !validUpgradeRelease([]byte(strings.Replace(rc, "false}", "true}", 1)), tag) {
		t.Fatal("RC 标签必须匹配预发布标记")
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
