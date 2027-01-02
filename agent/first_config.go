package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

const firstHook = "/etc/ocservpilot/disconnect-hook"

func ssPath(rpm bool) string {
	if rpm {
		return "/usr/sbin/ss"
	}
	return "/bin/ss"
}

func prepareFirstConfig(ctx context.Context, cfg protocol.FirstConfig, rpm bool) (original, candidate []byte, evidence string, exits []string, code string) {
	if !cfg.Valid() {
		return nil, nil, "", nil, "invalid_config"
	}
	// agent/ocserv.sha256 所列 1.6.1-3 包内的 ocserv.conf；RPM 改写了测试证书路径。
	digest := "e6f1b7c22177c1f5b030c204265c343e1755422a6529db2c769eec93c5a4245a"
	if rpm {
		digest = "f46b447578a9860b104495906097fb60563b45bfe27e15f561d478a3a3543ce5"
	}
	original = firstConfigFile(mainConfig, 0644)
	if fmt.Sprintf("%x", sha256.Sum256(original)) != digest {
		return nil, nil, "", nil, "template_mismatch"
	}
	base := "/etc/ocserv/" + cfg.Certificate
	cert := firstConfigFile(base+".crt", 0644)
	if !firstCertificate(cert, firstConfigFile(base+".key", 0600), cfg.Domain, nil) {
		return nil, nil, "", nil, "certificate_invalid"
	}
	passwd := firstConfigFile("/etc/ocserv/passwd", 0600)
	if !firstPassword(passwd) {
		return nil, nil, "", nil, "passwd_invalid"
	}
	if string(firstConfigFile(firstHook, 0755)) != "#!/bin/sh\nexec /usr/bin/ocpilot-agent hook disconnect\n" {
		return nil, nil, "", nil, "hook_invalid"
	}
	if data, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward"); err != nil || strings.TrimSpace(string(data)) != "1" {
		return nil, nil, "", nil, "forwarding_disabled"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// 不试绑端口。通配监听要求 IPv4 和 IPv6 均无占用，UDP 还需检查已连接的套接字。
	for _, flags := range []string{"-Hlnt", "-Hanu"} {
		out, err := firstCommand(ctx, ssPath(rpm), flags, "sport", "=", ":"+strconv.Itoa(cfg.Port)).Output()
		if err != nil || len(bytes.TrimSpace(out)) != 0 {
			return nil, nil, "", nil, "port_unavailable"
		}
	}
	routes, code := firstRoutes(ctx, cfg)
	if code != "success" {
		return nil, nil, "", nil, code
	}
	candidate = renderFirstConfig(original, cfg)
	if err := testFirstConfig(ctx, candidate); err != nil {
		return nil, nil, "", nil, "test_config_failed"
	}
	// 预检与首启绑定同一证书、认证文件和各目标的实际出口，不回传文件内容。
	h := sha256.New()
	fmt.Fprintf(h, "%x%x", sha256.Sum256(cert), sha256.Sum256(passwd))
	for _, route := range routes {
		exits = append(exits, route.Dev)
		fmt.Fprintf(h, "|%s/%s/%s", route.Dev, route.Gateway, route.PrefSrc)
	}
	return original, candidate, fmt.Sprintf("%x", h.Sum(nil)), exits, "success"
}

// 只接受 root 控制的普通文件，证书私钥和密码文件不得向其他用户开放。
func firstConfigFile(path string, mode os.FileMode) []byte {
	for dir := filepath.Dir(path); dir != "/"; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&0022 != 0 {
			return nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Size() > 1<<20 ||
		info.Mode().Perm()&^mode != 0 || mode == 0755 && info.Mode().Perm()&0100 == 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

func firstCertificate(cert, key []byte, domain string, roots *x509.CertPool) bool {
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || leaf.IsCA {
		return false
	}
	intermediates := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		issuer, err := x509.ParseCertificate(der)
		if err != nil {
			return false
		}
		intermediates.AddCert(issuer)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{DNSName: domain, Roots: roots, Intermediates: intermediates})
	// 即使管理员把包自签测试证书导入了系统信任库，也不能直接信任叶证书。
	return err == nil && len(chains[0]) > 1
}

// 1.6.1 的 ocpasswd 在 glibc 上生成 $5$，旧 crypt 回退到 $1$；锁定后多一个 ! 前缀。
var firstCrypt = regexp.MustCompile(`^\$(5\$[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{43}|1\$[./0-9A-Za-z]{1,8}\$[./0-9A-Za-z]{22})$`)

func firstPassword(data []byte) bool {
	seen := make(map[string]bool)
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		user, rest, _ := strings.Cut(line, ":")
		_, hash, ok := strings.Cut(rest, ":")
		if !ok || user == "" || len(user) >= 64 || strings.HasPrefix(user, "#") || seen[user] {
			continue
		}
		seen[user] = true // plain 认证只读取首条匹配用户名的记录。
		if len(line) <= 510 && !strings.ContainsRune(line, 0) && firstCrypt.MatchString(hash) {
			return true
		}
	}
	return false
}

type firstRoute struct {
	Dst, Dev, Gateway, PrefSrc, Type string
}

var firstDevice = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,14}$`)

func firstRoutes(ctx context.Context, cfg protocol.FirstConfig) ([]firstRoute, string) {
	query := func(args ...string) ([]firstRoute, error) {
		cmd := firstCommand(ctx, "/sbin/ip", append([]string{"-j", "-4", "route"}, args...)...)
		out, err := cmd.Output()
		var routes []firstRoute
		if err == nil {
			err = json.Unmarshal(out, &routes)
		}
		return routes, err
	}
	pool := netip.MustParsePrefix(cfg.Pool)
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, "route_unavailable"
	}
	for _, addr := range addrs {
		subnet, err := netip.ParsePrefix(addr.String())
		if err != nil {
			return nil, "route_unavailable"
		}
		if pool.Overlaps(subnet) {
			return nil, "pool_conflict"
		}
	}
	table, err := query("show", "table", "all")
	if err != nil || len(table) == 0 {
		return nil, "route_unavailable"
	}
	for _, route := range table {
		if route.Dst == "default" {
			continue
		}
		dst := route.Dst
		if !strings.Contains(dst, "/") {
			dst += "/32"
		}
		subnet, err := netip.ParsePrefix(dst)
		if err != nil {
			return nil, "route_unavailable"
		}
		if subnet.Bits() != 0 && pool.Overlaps(subnet) {
			return nil, "pool_conflict"
		}
	}
	var exits []firstRoute
	for i := range max(1, len(cfg.Routes)) {
		var routes []firstRoute
		if cfg.FullTunnel {
			routes, err = query("show", "default")
		} else {
			target := netip.MustParsePrefix(cfg.Routes[i])
			if pool.Overlaps(target) {
				return nil, "pool_conflict"
			}
			addr := target.Addr()
			if target.Bits() < 31 {
				addr = addr.Next() // 避免查询直连网段的广播地址。
			}
			if !addr.IsGlobalUnicast() {
				return nil, "route_unavailable"
			}
			routes, err = query("get", addr.String())
		}
		if err != nil || len(routes) == 0 {
			return nil, "route_unavailable"
		}
		r := routes[0]
		// 分流可到达本机服务地址，内核对该地址返回 local dev lo；它不是默认出口。
		local := !cfg.FullTunnel && r.Type == "local"
		if !firstDevice.MatchString(r.Dev) || !local && r.Type != "" && r.Type != "unicast" {
			return nil, "route_unavailable"
		}
		iface, err := net.InterfaceByName(r.Dev)
		if err != nil || !local && iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 {
			return nil, "route_unavailable"
		}
		exits = append(exits, r)
	}
	return exits, "success"
}

func renderFirstConfig(original []byte, cfg protocol.FirstConfig) []byte {
	base := "/etc/ocserv/" + cfg.Certificate
	pool := netip.MustParsePrefix(cfg.Pool)
	routes := cfg.Routes
	if cfg.FullTunnel {
		routes = []string{"default"}
	}
	// plain 认证不使用客户端 CA；按包模板分别写入网络地址和掩码。
	values := map[string][]string{
		"default-domain": {cfg.Domain}, "server-cert": {base + ".crt"}, "server-key": {base + ".key"}, "ca-cert": nil,
		"tcp-port": {strconv.Itoa(cfg.Port)}, "udp-port": {strconv.Itoa(cfg.Port)},
		"max-clients": {strconv.Itoa(cfg.MaxClients)}, "max-same-clients": {strconv.Itoa(cfg.MaxSame)},
		"ipv4-network": {pool.Addr().String()}, "ipv4-netmask": {net.IP(net.CIDRMask(pool.Bits(), 32)).String()},
		"dns": cfg.DNS, "route": routes, "use-occtl": {"true"},
	}
	var out bytes.Buffer
	for line := range strings.Lines(string(original)) {
		name, _, _ := strings.Cut(line, " = ")
		list, ok := values[name]
		if !ok {
			out.WriteString(line)
			continue
		}
		for _, value := range list {
			fmt.Fprintf(&out, "%s = %s\n", name, value)
		}
		values[name] = nil // DNS 和路由各替换整组。
	}
	fmt.Fprintf(&out, "\ndisconnect-script = %s\n", firstHook)
	return out.Bytes()
}

func testFirstConfig(ctx context.Context, candidate []byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(mainConfig), ".ocserv-first-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(f.Name())) }()
	_, err = f.Write(candidate)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return firstCommand(ctx, "/usr/sbin/ocserv", "--test-config", "--config", f.Name()).Run()
}
