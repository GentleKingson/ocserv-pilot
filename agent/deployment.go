package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

// ProbeSetup 仅在空机接入期间调用。返回 nil, nil 时应尝试采集，让真实故障正常告警。
func ProbeSetup(ctx context.Context) (*protocol.OcservSetup, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	unit, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", "ocserv.service", "-p", "LoadState", "-p", "ActiveState").Output()
	if err != nil {
		return nil, fmt.Errorf("读取 ocserv.service 状态: %w", err)
	}
	var load, active string
	for line := range strings.Lines(string(unit)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "LoadState":
			load = value
		case "ActiveState":
			active = value
		}
	}
	if active == "active" || active == "reloading" || active == "failed" {
		return nil, nil
	}
	if active != "inactive" || load != "not-found" && load != "loaded" {
		return nil, fmt.Errorf("ocserv.service 状态待核实: %s/%s", load, active)
	}
	return probePackage(ctx, load == "not-found")
}

func probePackage(ctx context.Context, expectMissing bool) (*protocol.OcservSetup, error) {
	release, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return nil, err
	}
	var distro, version string
	for line := range strings.Lines(string(release)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "ID":
			distro = strings.Trim(value, `"'`)
		case "VERSION_ID":
			version = strings.Trim(value, `"'`)
		}
	}
	if distro == "" || version == "" {
		return nil, errors.New("无法识别系统版本")
	}
	setup := &protocol.OcservSetup{Platform: distro + " " + version, Arch: runtime.GOARCH}
	var cmd *exec.Cmd
	var missing string
	switch distro {
	case "debian", "ubuntu":
		cmd = exec.CommandContext(ctx, "/usr/bin/dpkg-query", "-W", "-f=${db:Status-Status} ${Version}", "ocserv")
		missing = "dpkg-query: no packages found matching ocserv\n"
	case "rocky", "almalinux", "rhel":
		cmd = exec.CommandContext(ctx, "/usr/bin/rpm", "-q", "--qf", "installed %{VERSION}-%{RELEASE}\\n", "ocserv")
		missing = "package ocserv is not installed\n"
	default:
		return nil, errors.New("不支持的节点系统")
	}
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	output, err := cmd.CombinedOutput()
	if err != nil {
		var exit *exec.ExitError
		if expectMissing && errors.As(err, &exit) && exit.ExitCode() == 1 && string(output) == missing {
			return setup, nil
		}
		return nil, fmt.Errorf("核对 ocserv 包与服务状态失败: %w", err)
	}
	// Agent DEB 的 Suggests 会让 dpkg 认识包名，即使从未安装也会返回 0。
	if expectMissing && (distro == "debian" || distro == "ubuntu") && string(output) == "not-installed " {
		return setup, nil
	}
	fields := strings.Fields(string(output))
	if expectMissing || len(fields) != 2 || fields[0] != "installed" {
		return nil, errors.New("ocserv 包未安装完整或缺少服务单元")
	}
	setup.PackageVersion = fields[1]
	return setup, nil
}
