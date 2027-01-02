package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/GentleKingson/ocserv-pilot/internal/upgrade"
	"github.com/GentleKingson/ocserv-pilot/protocol"
	"golang.org/x/sys/unix"
)

const (
	tunerBinary    = "/usr/local/sbin/ocserv-tuner"
	tunerTag       = protocol.TunerRelease
	tunerAsset     = "ocserv-tuner-" + tunerTag + "-linux-" + runtime.GOARCH + ".tar.gz"
	tunerUnits     = "/etc/systemd/system/"
	tunerRecovery  = "ocserv-tuner-recovery.service"
	tunerQueue     = "ocserv-tuner-qdisc.service"
	tunerGuard     = tunerUnits + "ocserv.service.d/80-ocserv-tuner-guard.conf"
	tunerGuardText = `[Unit]
After=ocserv-tuner-recovery.service

[Service]
ExecStartPre=/usr/local/sbin/ocserv-tuner recover --startup-check ocserv.service
`
)

type tunerFile struct{ path, digest string }

// 从 v0.2.2 验签后的两个归档提取。离线检查也必须先核对内容，不能执行未知程序来判断版本。
var tunerFiles = []tunerFile{
	{tunerBinary, map[string]string{
		"amd64": "0fe97a9665c03c245725d95ea86b7a5bbbe7c88dcac3493e4cb76c9f0abe3819",
		"arm64": "e6b81a2764954317772b889332c064ea460002abafd3d5781b4d62de35cb7a29",
	}[runtime.GOARCH]},
	{tunerUnits + tunerRecovery, "ffcd5d1af9465d9a87cca67be2a46ad832fb55ab36a187a700f2b03538a6ae3c"},
	{tunerUnits + tunerQueue, "160ad0b07a32fae9f61f9bc329916c7a28ebcc4e2162e457bf64f0a46bec3c2e"},
	{tunerUnits + "ocserv-tuner-rollback@.service", "4e682959910bf300f8bef6be4486eed5cb6c898c7ffbc3f8d66cabcd272d5daf"},
	{tunerGuard, fmt.Sprintf("%x", sha256.Sum256([]byte(tunerGuardText)))},
}

func tunerManifest(sums, sig []byte) (string, error) {
	// ocserv-tuner v0.2.2 install.sh 中的 Ed25519 公钥（去掉 SPKI 头）。
	key, err := hex.DecodeString("f0ae7ca91494366bd103d6cb2ed416fb1000bdc89996ff270ce6b84d498bf18b")
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, sums, sig) {
		return "", errors.New("ocserv-tuner 清单签名无效")
	}
	var digest string
	for line := range strings.Lines(string(sums)) {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != tunerAsset {
			continue
		}
		b, err := hex.DecodeString(f[0])
		if digest != "" || len(f) != 2 || err != nil || len(b) != sha256.Size {
			return "", errors.New("ocserv-tuner 清单摘要重复或无效")
		}
		digest = strings.ToLower(f[0])
	}
	if digest == "" {
		return "", errors.New("ocserv-tuner 清单缺少本机安装包")
	}
	return digest, nil
}

func unpackTuner(data []byte) (map[string][]byte, error) {
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	tr := tar.NewReader(io.LimitReader(z, 17<<20))
	files := make(map[string][]byte)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 16<<20 || files[h.Name] != nil || len(files) >= len(tunerFiles) {
			return nil, errors.New("ocserv-tuner 归档条目无效")
		}
		files[h.Name], err = io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
	}
	if string(files["SCHEMA"]) != "1 "+tunerTag+" linux "+runtime.GOARCH+"\n" {
		return nil, errors.New("ocserv-tuner 版本或架构不符")
	}
	files[filepath.Base(tunerGuard)] = []byte(tunerGuardText)
	for _, file := range tunerFiles {
		if fmt.Sprintf("%x", sha256.Sum256(files[filepath.Base(file.path)])) != file.digest {
			return nil, fmt.Errorf("ocserv-tuner 归档内容不符: %s", file.path)
		}
	}
	return files, nil
}

func tunerDir(path string, create bool) error {
	if path == "/" {
		return nil
	}
	if err := tunerDir(filepath.Dir(path), create); err != nil {
		return err
	}
	mode := os.FileMode(0755)
	if path == "/run/ocserv-tuner" || path == "/var/lib/ocserv-tuner" {
		mode = 0700
	}
	if create {
		if err := os.Mkdir(path, mode); err == nil {
			// Agent 的 UMask=0077，只有本次新建的公共目录需要恢复遍历权限。
			if err := os.Chmod(path, mode); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode().Perm()&0022 != 0 || mode == 0700 && info.Mode().Perm() != mode {
		return fmt.Errorf("ocserv-tuner 目录权限不安全: %s", path)
	}
	return nil
}

func (f tunerFile) check() error {
	if err := tunerDir(filepath.Dir(f.path), false); err != nil {
		return err
	}
	info, err := os.Lstat(f.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != 0 || info.Mode()&(0022|os.ModeSetuid|os.ModeSetgid) != 0 ||
		info.Size() > 16<<20 || f.path == tunerBinary && info.Mode().Perm()&0100 == 0 {
		return fmt.Errorf("ocserv-tuner 文件或权限异常: %s", f.path)
	}
	data, err := os.ReadFile(f.path)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != f.digest {
		return fmt.Errorf("ocserv-tuner 文件内容不符: %s", f.path)
	}
	return nil
}

func checkTunerVersion(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := firstCommand(ctx, path, "version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "ocserv-tuner "+tunerTag+" linux/"+runtime.GOARCH {
		return errors.Join(errors.New("ocserv-tuner 版本检查失败"), err)
	}
	return nil
}

func checkTuner(ctx context.Context) error {
	if err := tunerFiles[0].check(); err != nil {
		return err
	}
	return checkTunerVersion(ctx, tunerBinary)
}

func tunerUnit(ctx context.Context, name string) (map[string]string, error) {
	out, err := firstCommand(ctx, "/usr/bin/systemctl", "show", name, "--all", "-p", "LoadState,User,After,ExecStart,ExecStartPre,UnitFileState").Output()
	if err != nil {
		return nil, err
	}
	fields := map[string]string{}
	for line := range strings.Lines(string(out)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		fields[key] = value
	}
	if name == "ocserv.service" && fields["LoadState"] == "not-found" {
		return fields, nil // 与官方安装器一致，允许先预装启动保护。
	}
	user, ok := fields["User"]
	if fields["LoadState"] != "loaded" || !ok || (user != "" && user != "root" && user != "0") {
		return nil, fmt.Errorf("%s 未加载或未以 root 运行", name)
	}
	return fields, nil
}

func tunerGuardActive(service, recovery, queue map[string]string) bool {
	const command = "argv[]=" + tunerBinary + " recover "
	if recovery["UnitFileState"] != "enabled" || queue["UnitFileState"] != "enabled" ||
		!strings.Contains(recovery["ExecStart"], command+"--boot ; ignore_errors=no") ||
		!strings.Contains(queue["ExecStart"], command+"--queue ; ignore_errors=no") ||
		slices.Contains(strings.Fields(recovery["After"]), "ocserv.service") {
		return false
	}
	return service["LoadState"] == "not-found" || slices.Contains(strings.Fields(service["After"]), tunerRecovery) &&
		strings.Contains(service["ExecStartPre"], command+"--startup-check ocserv.service ; ignore_errors=no")
}

func checkTunerRecovery(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, file := range tunerFiles[1:] {
		if err := file.check(); err != nil {
			return err
		}
	}
	service, err := tunerUnit(ctx, "ocserv.service")
	if err != nil {
		return err
	}
	recovery, err := tunerUnit(ctx, tunerRecovery)
	if err != nil {
		return err
	}
	queue, err := tunerUnit(ctx, tunerQueue)
	if err != nil {
		return err
	}
	if !tunerGuardActive(service, recovery, queue) {
		return errors.New("ocserv-tuner 恢复单元或启动保护未生效")
	}
	return nil
}

func installTuner(ctx context.Context) (string, error) {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" || tunerFiles[0].digest == "" {
		return "failed", errors.New("安装 ocserv-tuner 要求 root 和 Linux amd64/arm64")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	const base = "https://github.com/GentleKingson/ocserv-tuner/releases/download/" + tunerTag + "/"
	var sums, sig, archive bytes.Buffer
	if err := upgrade.Fetch(ctx, base+"SHA256SUMS", &sums, 1<<20); err != nil {
		return "download_failed", err
	}
	if err := upgrade.Fetch(ctx, base+"SHA256SUMS.sig", &sig, ed25519.SignatureSize); err != nil {
		return "download_failed", err
	}
	digest, err := tunerManifest(sums.Bytes(), sig.Bytes())
	if err != nil {
		return "signature_invalid", err
	}
	if err = upgrade.Fetch(ctx, base+tunerAsset, &archive, 16<<20); err != nil {
		return "download_failed", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())) != digest {
		return "digest_mismatch", errors.New("ocserv-tuner 安装包 SHA-256 不匹配")
	}
	files, err := unpackTuner(archive.Bytes())
	if err != nil {
		return "digest_mismatch", err
	}

	// 下载完成才与官方安装、升级和卸载互斥。先核对全部目标，再补齐缺失文件。
	if err = tunerDir("/run/ocserv-tuner", true); err != nil {
		return "failed", err
	}
	lock, err := os.OpenFile("/run/ocserv-tuner/tuner.lock", os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return "failed", err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return "failed", err
	}
	if _, err = tunerUnit(ctx, "ocserv.service"); err != nil {
		return "recovery_missing", err
	}
	for _, file := range tunerFiles {
		if err = file.check(); err == nil {
			delete(files, filepath.Base(file.path))
		} else if !errors.Is(err, os.ErrNotExist) {
			return "existing_install", err
		}
	}
	for _, dir := range []string{filepath.Dir(tunerBinary), filepath.Dir(tunerGuard), "/var/lib/ocserv-tuner"} {
		if err = tunerDir(dir, true); err != nil {
			return "failed", err
		}
	}
	// 按安装顺序在同目录暂存，最后才发布启动保护，任何情况下不覆盖既有文件。
	staged := map[string]string{}
	for _, file := range tunerFiles {
		data := files[filepath.Base(file.path)]
		if data == nil {
			continue
		}
		f, err := os.CreateTemp(filepath.Dir(file.path), ".ocserv-tuner-*")
		if err != nil {
			return "failed", err
		}
		defer os.Remove(f.Name())
		mode := os.FileMode(0644)
		if file.path == tunerBinary {
			mode = 0755
		}
		if _, err = f.Write(data); err == nil {
			err = f.Chmod(mode)
		}
		if err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return "failed", err
		}
		staged[file.path] = f.Name()
	}
	bin := staged[tunerBinary]
	if bin == "" {
		bin = tunerBinary
	}
	if err = checkTunerVersion(ctx, bin); err != nil {
		return "failed", err
	}
	if err = firstCommand(ctx, bin, "recover", "--startup-check", "ocserv.service").Run(); err != nil {
		return "recovery_missing", err
	}
	for _, file := range tunerFiles {
		if file.path == tunerGuard {
			if err = firstCommand(ctx, "/usr/bin/systemctl", "--no-reload", "enable", tunerRecovery, tunerQueue).Run(); err != nil {
				return "recovery_missing", err
			}
		}
		if src := staged[file.path]; src != "" {
			if err = unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, file.path, unix.RENAME_NOREPLACE); err != nil {
				return "failed", err
			}
		}
	}
	if err = firstCommand(ctx, "/usr/bin/systemctl", "daemon-reload").Run(); err != nil {
		return "recovery_missing", err
	}
	if err = checkTunerRecovery(ctx); err != nil {
		return "recovery_missing", err
	}
	return "success", nil
}
