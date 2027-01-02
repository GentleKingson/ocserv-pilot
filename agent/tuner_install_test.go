package agent

import (
	"encoding/hex"
	"runtime"
	"testing"
)

func TestTunerInstallSignature(t *testing.T) {
	// v0.2.2 的原始 SHA256SUMS 与 SHA256SUMS.sig，不使用测试密钥替换信任根。
	const amd64 = "b2871ebfbfb980ba5b9e5f972c6735181472b708e336d878670a89512c287b01"
	const arm64 = "347933bc74efefa0bf9ed1e0cc5337a0492a5bd02bb9fd1894b10856245d3423"
	sums := []byte(amd64 + "  ocserv-tuner-v0.2.2-linux-amd64.tar.gz\n" + arm64 + "  ocserv-tuner-v0.2.2-linux-arm64.tar.gz\n")
	sig, err := hex.DecodeString("336bbf4444e1bc66cc2508f309722071e7a0967ae3f7d1097ff364d35376fd65b73935dbaa25006ee89cf57347da7038ac16fcf5ff8dba7145a3d36890980309")
	if err != nil {
		t.Fatal(err)
	}
	digest, err := tunerManifest(sums, sig)
	if err != nil || digest != map[string]string{"amd64": amd64, "arm64": arm64}[runtime.GOARCH] {
		t.Fatalf("本机安装包摘要 %q: %v", digest, err)
	}
	sig[0] ^= 1
	if _, err = tunerManifest(sums, sig); err == nil {
		t.Fatal("接受了错误签名")
	}
}

func TestTunerInstallRecovery(t *testing.T) {
	service := map[string]string{
		"LoadState":    "loaded",
		"After":        "network.target ocserv-tuner-recovery.service",
		"ExecStartPre": "{ path=/usr/local/sbin/ocserv-tuner ; argv[]=/usr/local/sbin/ocserv-tuner recover --startup-check ocserv.service ; ignore_errors=no ; }",
	}
	recovery := map[string]string{"UnitFileState": "enabled", "ExecStart": "argv[]=/usr/local/sbin/ocserv-tuner recover --boot ; ignore_errors=no"}
	queue := map[string]string{"UnitFileState": "enabled", "ExecStart": "argv[]=/usr/local/sbin/ocserv-tuner recover --queue ; ignore_errors=no"}
	if !tunerGuardActive(service, recovery, queue) {
		t.Fatal("未识别已生效的启动保护")
	}
	for _, test := range []struct {
		unit       map[string]string
		key, value string
	}{
		{service, "ExecStartPre", ""},
		{service, "After", "network.target"},
		{recovery, "After", "local-fs.target ocserv.service"},
		{recovery, "UnitFileState", "disabled"},
		{queue, "UnitFileState", "enabled-runtime"},
	} {
		old := test.unit[test.key]
		test.unit[test.key] = test.value
		if tunerGuardActive(service, recovery, queue) {
			t.Errorf("缺少恢复保护仍通过: %s=%s", test.key, test.value)
		}
		test.unit[test.key] = old
	}
}
