package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

func TestFirstConfigReplaceAndRestore(t *testing.T) {
	dir, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	path := filepath.Join(dir.Name(), "ocserv.conf")
	original, candidate := []byte("factory\n"), []byte("new configuration\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	check := func(want []byte) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != string(want) {
			t.Fatal(string(data), err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
			t.Fatal(info, err)
		}
		if files, err := os.ReadDir(dir.Name()); err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
	}
	if err := replaceFirstConfig(t.Context(), dir, original, candidate); err != nil {
		t.Fatal(err)
	}
	check(candidate)
	if err := replaceFirstConfig(t.Context(), dir, candidate, original); err != nil {
		t.Fatal(err)
	}
	check(original)
	edited := []byte("local edits\n")
	if err := os.WriteFile(path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	if replaceFirstConfig(t.Context(), dir, candidate, original) == nil {
		t.Fatal("恢复时覆盖了人工修改")
	}
	check(edited)
}

func TestFirstConfigRender(t *testing.T) {
	// ocserv-pkg 1.6.1-3 的相关行，注释和未授权的配置项保持原文。
	const original = `auth = "plain[passwd=/etc/ocserv/passwd]"
tcp-port = 443
udp-port = 443
server-cert = /etc/ssl/certs/ssl-cert-snakeoil.pem
server-key = /etc/ssl/private/ssl-cert-snakeoil.key
ca-cert = /etc/ssl/certs/ssl-cert-snakeoil.pem
max-clients = 16
max-same-clients = 2
use-occtl = true
default-domain = example.com
ipv4-network = 192.168.1.0
ipv4-netmask = 255.255.255.0
dns = 192.168.1.1
dns = 1.1.1.1
#route = default
route = 10.0.0.0/8
route = 172.16.0.0/12
route = 192.168.0.0/16
cisco-client-compat = true
`
	cfg := protocol.FirstConfig{Domain: "vpn.example.org", Certificate: "tls", Port: 4443,
		MaxClients: 30, MaxSame: 3, Pool: "10.77.0.0/23", DNS: []string{"9.9.9.9", "1.0.0.1"},
		Routes: []string{"192.0.2.0/24", "198.51.100.2/32"}}
	const want = `auth = "plain[passwd=/etc/ocserv/passwd]"
tcp-port = 4443
udp-port = 4443
server-cert = /etc/ocserv/tls.crt
server-key = /etc/ocserv/tls.key
max-clients = 30
max-same-clients = 3
use-occtl = true
default-domain = vpn.example.org
ipv4-network = 10.77.0.0
ipv4-netmask = 255.255.254.0
dns = 9.9.9.9
dns = 1.0.0.1
#route = default
route = 192.0.2.0/24
route = 198.51.100.2/32
cisco-client-compat = true

disconnect-script = /etc/ocservpilot/disconnect-hook
`
	if got := string(renderFirstConfig([]byte(original), cfg)); got != want {
		t.Fatalf("分流配置不符：\n%s", got)
	}
	cfg.Routes, cfg.FullTunnel = nil, true
	if got := string(renderFirstConfig([]byte(original), cfg)); got != strings.Replace(want, "route = 192.0.2.0/24\nroute = 198.51.100.2/32", "route = default", 1) {
		t.Fatalf("全隧道配置不符：\n%s", got)
	}
	cfg.Certificate = "../tls"
	if _, _, _, _, code := prepareFirstConfig(t.Context(), cfg, false); code != "invalid_config" {
		t.Fatalf("证书路径未拒绝：%s", code)
	}
}

func TestFirstConfigPassword(t *testing.T) {
	hash := "$5$0123456789abcdef$" + strings.Repeat("a", 43)
	locked := "alice:*:!" + hash + "\n"
	if firstPassword([]byte(locked + "alice:*:" + hash + "\nbob:*:$5$broken\n")) {
		t.Fatal("锁定、被遮蔽或截断的记录不能作为可用账号")
	}
	if !firstPassword([]byte(locked + "bob:*:" + hash + "\n")) {
		t.Fatal("未识别可用的 ocpasswd 记录")
	}
}

func TestFirstConfigCertificate(t *testing.T) {
	// 仅在内存中签发证书，不修改系统信任库或写入私钥。
	issue := func(name string, parent *x509.Certificate, signer ed25519.PrivateKey, expires time.Time) (*x509.Certificate, ed25519.PrivateKey, []byte, []byte) {
		t.Helper()
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: expires, BasicConstraintsValid: true, IsCA: parent == nil}
		if parent == nil {
			parent, signer = tmpl, key
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		private, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	}
	until := time.Now().Add(time.Hour)
	ca, signer, _, wrongKey := issue("CA", nil, nil, until)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	const host = "vpn.example.org"
	leaf, _, cert, key := issue(host, ca, signer, until)
	_, _, expired, expiredKey := issue(host, ca, signer, time.Now().Add(-time.Minute))
	if !firstCertificate(cert, key, host, pool) {
		t.Fatal("可信证书和对应私钥未通过")
	}
	if firstCertificate(cert, wrongKey, host, pool) || firstCertificate(cert, key, "other.example.org", pool) ||
		firstCertificate(cert, key, host, x509.NewCertPool()) || firstCertificate(expired, expiredKey, host, pool) {
		t.Fatal("错误私钥、域名、信任链或过期证书未拒绝")
	}
	leafOnly := x509.NewCertPool()
	leafOnly.AddCert(leaf)
	if firstCertificate(cert, key, host, leafOnly) {
		t.Fatal("直接信任叶证书不能替代 CA 签发")
	}
}
