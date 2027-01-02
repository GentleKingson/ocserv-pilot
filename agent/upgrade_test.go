package agent

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

func TestUpgradeRequest(t *testing.T) {
	const body = `{"ID":"bc42b574-9bc4-468a-b709-1908b0baca16","Version":"1.2.3","Deadline":60000000001}`
	if _, err := decodePackageRequest([]byte(body), "1.2.3-rc.1", 1, false); err != nil {
		t.Fatal(err)
	}
	install := strings.Replace(body, "1.2.3", "1.6.1-3", 1)
	if _, err := decodePackageRequest([]byte(install), "", 1, true); err != nil {
		t.Fatal(err)
	}
	if _, err := decodePackageRequest([]byte(body), "1.2.2", 1, true); err == nil {
		t.Fatal("首装接受了非核准版本")
	}
	versions := []string{"1.2.2", "1.2.3-rc.9", "1.2.3-rc.10", "1.2.3", "1.3.0-rc.1", "2.0.0"}
	for i, current := range versions {
		for j, target := range versions {
			request := strings.Replace(body, "1.2.3", target, 1)
			if _, err := decodePackageRequest([]byte(request), current, 1, false); (err == nil) != (j > i) {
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
		if _, err := decodePackageRequest([]byte(bad), "1.2.2", 1, false); err == nil {
			t.Errorf("误接受 %s", bad)
		}
		if _, err := decodePackageRequest([]byte(strings.Replace(bad, "1.2.3", "1.6.1-3", 1)), "", 1, true); err == nil {
			t.Errorf("首装入口误接受 %s", bad)
		}
	}
}

func TestOcservPackage(t *testing.T) {
	for _, tc := range []struct{ platform, arch, name, identity string }{
		{"debian 13", "arm64", "ocserv_1.6.1-3.deb13_arm64.deb", "ocserv 1.6.1-3~deb13 arm64"},
		{"ubuntu 22.04", "amd64", "ocserv_1.6.1-3.ubuntu22.04_amd64.deb", "ocserv 1.6.1-3~ubuntu22.04 amd64"},
		{"rocky 9.9", "arm64", "ocserv-1.6.1-3.el9.aarch64.rpm", "ocserv 0 aarch64 GentleKingson/ocserv-pkg 1.6.1-3.el9"},
		{"almalinux 10.3", "amd64", "ocserv-1.6.1-3.el10.x86_64.rpm", "ocserv 0 x86_64 GentleKingson/ocserv-pkg 1.6.1-3.el10"},
	} {
		pkg, err := selectOcservPackage(protocol.OcservSetup{Platform: tc.platform, Arch: tc.arch})
		digest, decodeErr := hex.DecodeString(pkg.digest)
		if err != nil || pkg.name != tc.name || pkg.identity != tc.identity || decodeErr != nil || len(digest) != 32 {
			t.Errorf("%s/%s 选包错误: %+v %v", tc.platform, tc.arch, pkg, err)
		}
	}
	for _, setup := range []protocol.OcservSetup{
		{Platform: "rhel 9.9", Arch: "amd64"}, {Platform: "debian 12", Arch: "386"}, {Platform: "ubuntu 26.04", Arch: "arm64"},
	} {
		if _, err := selectOcservPackage(setup); err == nil {
			t.Errorf("未核准的平台: %+v", setup)
		}
	}
}
