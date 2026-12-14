# OcservPilot DEB 验收

在 [Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml) 选择 **Run workflow**，填写候选版本 `X.Y.Z`。手动运行只验收，即使选择 Tag 也不会发布。推送正式标签 `vX.Y.Z` 会运行同一套流程，通过后自动发布。

## 三阶段

1. **build** 运行 [一键安装脚本回归](../install.sh) 和 Go 回归，确定上一正式 Release 和 ocserv 版本。首次无正式版时只接受 `0.1.0`，后续版本必须递增，草稿与预发布不作基线。[打包脚本](../../deploy/package.sh) 生成双架构 Server、Agent 四个 DEB 和 `SHA256SUMS`，作为同一份 Artifact 保留 30 天。
2. **acceptance** 按构建输出的 Artifact ID 下载并核对四个包的摘要。Debian 12/13、Ubuntu 22.04/24.04 分别使用原生 amd64 和 arm64 GitHub Hosted Runner，八项并行。每项用 rootful Podman 从[固定多架构索引摘要](images)构建本地镜像，校验 ocserv 和所需旧版 DEB，在一次性容器内依次验收手动部署和一键安装。
3. **release** 仅正式标签推送且八项全部成功时执行。只有此任务有仓库写权限。复核标签提交和同一 Artifact 的摘要后，发布四个 DEB 和摘要文件。

失败时在对应矩阵任务查看阶段、异常类型和行号。其余环境继续执行。修复临时环境问题后使用 **Re-run failed jobs**。变更代码或需要重新构建时发起新的验收。禁止上传容器镜像、原始日志、密码或 Token。

## 隔离验收范围

- 检查首装默认停用、管理员初始化、HTTPS 登录建节点、服务启动与心跳。真实 OpenConnect 连接上传下载，核对 TUN、断线 Hook、流量入账及两端同步。
- 保留已同步历史和离线待传数据，验证运行中拒绝覆盖。首版停服同版重装，后续从上一正式版先升级 Server 再升级 Agent。核对包版本、配置、开机状态、数据库、节点世代及补传。
- 解除 Hook 后卸载并重装，验证保留数据。用候选包检查双向传输、账户与 sudo 边界、按会话踢线和结果回传。检查凭据保护、Hook 卸载保护和两角色独立清除。
- 运行 `doctor server` 检查中心。无连接时确认 `doctor agent` 通过 HTTPS 认证并跳过 TUN 检查，有连接时要求身份字段与 TUN 计数可读。
- 独立比对已安装的 sudoers、Hook 与当前提交的模板指令。以节点账户实测 users、status、bans 采集和两次 sudo 拒绝。按 sudo PID 核对三次采集均无成功或 PAM 会话日志，并要求同账户拒绝对照可见。journal 不可读、格式异常或缺少对照均阻断验收。

清除两端后运行当前提交的 [install.sh](../../install.sh)。Server 经 `releases/latest` 选择候选版本，在伪终端初始化管理员并验证登录。Agent 按指定版本安装，检查断线 Hook、服务启用、首次心跳、普通重跑和 Token 轮换后的新心跳。

仅在一次性容器内将 `github.com` 解析到 `127.0.0.1`，由容器 CA 签发域名证书。Nginx 在回环地址提供候选包和同一 Artifact 的摘要。验收先用 curl 核对 HTTPS 连接地址和摘要文件，保留脚本自身的 TLS、摘要和包元数据校验。

`setup.sh` 和 `guest.py` 会修改网络、证书、服务和系统包，仅在一次性容器运行。[入口](container.sh) 使用 Podman systemd mode、私有 cgroup v2 命名空间和独立桥接网络，映射 /dev/net/tun。容器内的 OpenConnect 在独立网络命名空间运行，通过 veth 连接 ocserv。退出时清理容器、本地构建镜像和临时包。部署约定见[部署手册](../../docs/deploy.md)。

## 本地回归

使用 [go.mod](../../go.mod) 指定的工具链，在仓库根目录运行。最后一条仅在允许免密 sudo 的隔离 Linux 环境执行，两个 chroot 用例需要 root。

```sh
CI=true timeout 30s bash tests/install.sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -exec 'sudo -n' -run '^TestAcceptance(Commands|Target)$' ./agent ./ocserv
```
