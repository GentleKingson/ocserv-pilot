# OcservPilot DEB 验收

在 [Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml) 选择 **Run workflow**，填写 `X.Y.Z` 或 `X.Y.Z-rc.N`。手动运行只验收，即使选择 Tag 也不会发布。

## 候选版发布与真机验收

1. 在待验收提交上打标签，例如 `git tag v0.1.2-rc.1 <提交SHA>`，然后 `git push origin refs/tags/v0.1.2-rc.1`。编号 N 为无前导零的正整数。八项验收通过后自动创建 GitHub Pre-release，Latest 仍指向正式版。
2. 用[指定 RC 的安装命令](../../docs/deploy.md#安装候选版)在目标真机验收。检查管理员密码隐藏、输错确认后同版本重跑、登录、节点接入和心跳。修复后递增 RC 编号重新验收，保留原标签。
3. **推送正式标签即确认真机验收通过。** 核对通过验收的 RC，在其原提交上打正式标签。即使 main 已前进，也使用 RC 对应的提交。

   ```sh
   git fetch origin tag v0.1.2-rc.1
   git tag v0.1.2 'v0.1.2-rc.1^{commit}'
   git push origin refs/tags/v0.1.2
   ```

正式标签重新构建正式版本号的 DEB 并执行完整验收。发布前校验同一 `X.Y.Z` 下至少有一个已发布的 Pre-release，其 RC 标签解析到同一提交。草稿、仅有标签或提交不同都会阻止发布。正式 Release 成为 Latest。两类发布均使用 GitHub 自动生成的更新日志，比较起点为上一正式版。

## 三阶段

1. **build** 运行 [一键安装脚本回归](../install.sh) 和 Go 回归，确定上一正式 Release 和 ocserv 版本。首次无正式版时只接受 `0.1.0`，后续版本必须递增，草稿与预发布不作基线。[打包脚本](../../deploy/package.sh) 生成双架构 Server、Agent 四个 DEB 和 `SHA256SUMS`，作为同一份 Artifact 保留 30 天。
2. **acceptance** 按构建输出的 Artifact ID 下载并核对四个包的摘要。Debian 12/13、Ubuntu 22.04/24.04 分别使用原生 amd64 和 arm64 GitHub Hosted Runner，八项并行。每项用 rootful Podman 从[固定多架构索引摘要](images)构建本地镜像，校验 ocserv 和所需旧版 DEB，在一次性容器内依次验收手动部署和一键安装。
3. **release** 仅 RC 或正式标签推送且八项全部成功时执行。只有此任务有仓库写权限。复核标签提交和同一 Artifact 的摘要后，发布四个 DEB 和摘要文件。

失败时在对应矩阵任务查看阶段、异常类型和行号。其余环境继续执行。修复临时环境问题后使用 **Re-run failed jobs**。变更代码或需要重新构建时发起新的验收。禁止上传容器镜像、原始日志、密码或 Token。

## 隔离验收范围

- 检查首装默认停用、管理员初始化、HTTPS 登录建节点、服务启动与心跳。真实 OpenConnect 连接上传下载，核对 TUN、断线 Hook、流量入账及两端同步。
- 保留已同步历史和离线待传数据，验证运行中拒绝覆盖。首版停服同版重装，后续从上一正式版先升级 Server 再升级 Agent。核对包版本、配置、开机状态、数据库、节点世代及补传。
- 解除 Hook 后卸载并重装，验证保留数据。用候选包检查双向传输、账户与 sudo 边界、按会话踢线和结果回传。检查凭据保护、Hook 卸载保护和两角色独立清除。
- 运行 `doctor server` 检查中心。无连接时确认 `doctor agent` 通过 HTTPS 认证并跳过 TUN 检查，有连接时要求身份字段与 TUN 计数可读。
- 独立比对已安装的 sudoers、Hook 与当前提交的模板指令。以节点账户实测 users、status、bans 采集，检查 `privileged upgrade` 拒绝非法输入和额外参数。按 sudo PID 核对三次采集均无成功或 PAM 会话日志，并要求同账户拒绝对照可见。journal 不可读、格式异常或缺少对照均阻断验收。

清除两端后运行当前提交的 [install.sh](../../install.sh)。正式版经 `releases/latest` 安装，RC 验收时该地址仍指向上一正式版，Server 显式指定 RC。在伪终端用 `curl | sudo -n bash` 验证密码隐藏、终端恢复、确认不一致、无终端拒绝、断点重跑、登录和控制台内嵌版本。Agent 按指定版本安装，检查断线 Hook、服务启用、首次心跳、普通重跑和 Token 轮换后的新心跳。

**发布后另做远程升级实测**：发布前的容器验收不安装尚未发布的远程包。用已支持升级的上一版或同版 RC Agent 连接新版正式中心，记录数据库世代、流量、待传数据和 ocserv 主进程 PID。按[控制台升级步骤](../../docs/deploy.md#从控制台升级-agent)操作，核对临时服务日志、备份、目标版本心跳、世代和补传，确认 ocserv PID 未变。另在隔离机阻断 GitHub API，确认任务失败且 Agent PID 不变。

一键卸载验收覆盖无终端和取消确认、重复卸载、保留用户编辑、已在线连接断开时不再调用原 Hook、待传事件阻止清除、先卸载后清除与直接清除。核对复用账户保留、新建专属账户和安装记录清除、同机 Server 进程及原世代不变。

仅在一次性容器内将 `github.com` 解析到 `127.0.0.1`，由容器 CA 签发域名证书。Nginx 在回环地址提供候选包和同一 Artifact 的摘要。验收先用 curl 核对 HTTPS 连接地址和摘要文件，保留脚本自身的 TLS、摘要和包元数据校验。

`setup.sh` 和 `guest.py` 会修改网络、证书、服务和系统包，仅在一次性容器运行。[入口](container.sh) 使用 Podman systemd mode、私有 cgroup v2 命名空间和独立桥接网络，映射 /dev/net/tun。容器内的 OpenConnect 在独立网络命名空间运行，通过 veth 连接 ocserv。退出时清理容器、本地构建镜像和临时包。部署约定见[部署手册](../../docs/deploy.md)。

## 本地回归

使用 [go.mod](../../go.mod) 指定的工具链，在仓库根目录运行。最后一条仅在允许免密 sudo 的隔离 Linux 环境执行，两个 chroot 用例需要 root。

```sh
CI=true timeout 30s bash tests/install.sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -exec 'sudo -n' -run '^TestAcceptance(Commands|Target)$' ./agent ./ocserv
```
