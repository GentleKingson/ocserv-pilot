# OcservPilot DEB 验收

只想验证改动？在 [Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml) 选择 **Run workflow**，填入高于上一正式版的版本号，不带 `v`。手动运行即使选了标签也不会发布。只做[本地回归](#本地回归)无需创建标签。

| 触发方式 | 示例 | 八组环境全部通过后 |
| --- | --- | --- |
| 手动运行 | `0.1.3-rc.1` | 保留构建产物，不创建 Release |
| 推送候选版标签 | `v0.1.3-rc.1` | 创建预发布，Latest 不变 |
| 推送正式版标签 | `v0.1.3` | 创建正式发布并设为 Latest |

示例假设上一正式版是 `0.1.2`。工作流按 dpkg 版本顺序比较，忽略草稿和预发布。首次发布只接受 `0.1.0`。

## 候选版发布与真机验收

正式版可直接发布，无需先发布 RC。涉及数据库迁移、特权操作或安装升级时，建议先发布 RC 做真机验收。

1. 核对待验收提交，用 `git tag v0.1.3-rc.1 <提交SHA>` 打标签。RC 编号从 1 开始，不带前导零。
2. 确认要发布候选版后，执行 `git push origin refs/tags/v0.1.3-rc.1`。等待预发布生成。
3. 在真机上[安装候选版](../../docs/install.md#安装候选版)，把脚本标签和 `--version` 都换成本次版本。确认终端不回显密码，两次输入不一致后可以重新安装。登录中心，接入节点，核对心跳和断线记录。
4. 需要修复时保留原标签，递增 RC 编号后重新验收。

## 正式版发布

核对待发布提交，用 `git tag v0.1.3 <提交SHA>` 打标签。确认正式发布后执行 `git push origin refs/tags/v0.1.3`。工作流按正式版本号重新构建并验收，不复用 RC 包。两类发布的更新日志都从上一正式版开始比较。

## 工作流检查什么？

1. `build` 确定上一正式版和 ocserv 版本，运行[安装脚本回归](../install.sh)和 Go 测试。[打包脚本](../../deploy/package.sh)生成四个 DEB 和 `SHA256SUMS`。工作流另行归档同一提交的源码和 Go 依赖，生成独立摘要。[许可验收](../licenses.sh)核对离线依赖、许可文件和源码地址。整组产物保留 30 天。
2. `acceptance` 按构建产物 ID 下载并核对摘要。Debian 12/13、Ubuntu 22.04/24.04 各用原生 amd64 和 arm64 运行器，八组并行。每组用 root 权限运行 Podman，按[固定镜像摘要](images)构建环境，校验 ocserv 和所需旧版 DEB，再测试手动部署和一键安装。
3. `release` 复核标签指向的提交和同一批产物的摘要，发布四个 DEB、`SHA256SUMS`、对应源码包及其 `.sha256`。只有此任务有仓库写权限。

失败时在对应矩阵任务查看阶段、异常类型和行号。其余环境继续执行。修复临时环境问题后使用 **Re-run failed jobs**。变更代码或需要重新构建时发起新的验收。禁止上传容器镜像、原始日志、密码或 Token。

## 隔离验收范围

- 首次安装 DEB 后，确认服务没有自动启动。设置管理员密码，启动中心，通过 HTTPS 登录并创建节点。启动 Agent 后检查心跳。用 OpenConnect 连接节点并上传、下载文件，核对 TUN 计数、断线 Hook、流量入账和两端同步结果。
- 保留已同步的历史记录和离线期间的待传数据，确认服务运行时无法覆盖安装。首版测试停服后重装同一版本。后续版本从上一正式版升级，先升级 Server，再升级 Agent。核对包版本、配置、开机自启设置、数据库、节点世代和补传结果。
- 解除 Hook 后卸载并重装，验证保留数据。用候选包检查双向传输、账户与 sudo 边界、按会话踢线和结果回传。检查凭据保护、Hook 卸载保护和两角色独立清除。
- 运行 `doctor server` 检查中心。无连接时确认 `doctor agent` 通过 HTTPS 认证并跳过 TUN 检查，有连接时要求身份字段与 TUN 计数可读。
- 独立比对已安装的 sudoers、Hook 与当前提交的模板指令。以节点账户实测 users、status、bans 采集，检查 `privileged upgrade` 拒绝非法输入和额外参数。按 sudo PID 核对三次采集均无成功或 PAM 会话日志，并要求同账户拒绝对照可见。journal 不可读、格式异常或缺少对照均阻断验收。

### 安装与卸载脚本

清除两端后，容器运行当前提交的 [install.sh](../../install.sh)。正式版经 `releases/latest` 安装。验收 RC 时该地址仍指向上一正式版，Server 显式指定 RC。

- 中心：在伪终端用 `curl | sudo -n bash` 和 `--skip-caddy` 验证密码隐藏、终端恢复、确认不一致、无终端拒绝、中断后重跑、登录和控制台版本。此步骤不验证公网证书签发。
- 节点：按指定版本安装，检查断线 Hook、服务启用、首次心跳、普通重跑和 Token 轮换后的新心跳。

一键卸载分别测试无终端、取消确认、重复卸载、先卸载后清除和直接清除。检查以下结果：

- 用户对配置的修改仍在，卸载前已建立的连接断开时不再调用原 Hook。
- 还有待传事件时，脚本拒绝清除数据。
- 清除成功后，原有账户仍在，安装时新建的专属账户和安装记录已删除。
- 同机 Server 进程和原有世代保持不变。

### 容器如何隔离？

> [!WARNING]
> `setup.sh` 和 `guest.py` 会修改网络、证书、服务和系统包。只在一次性容器内运行，切勿直接在部署主机执行。

容器内将 `github.com` 解析到 `127.0.0.1`，由容器 CA 签发域名证书。Nginx 在回环地址提供候选包和同一批产物的摘要。验收先用 curl 核对 HTTPS 连接地址和摘要文件，保留脚本自身的 TLS、摘要和包元数据校验。

[容器入口](container.sh)使用 Podman systemd 模式、私有 cgroup v2 命名空间和独立桥接网络，映射 `/dev/net/tun`。OpenConnect 在独立网络命名空间运行，通过 veth 连接 ocserv。退出时清理容器、本地构建镜像和临时包。

## 发布后验证远程升级

发布前在仓库启用[不可变发布](../../docs/upgrade.md#校验和备份)。发布后将 `vX.Y.Z` 换成目标标签，运行 `gh api repos/GentleKingson/ocserv-pilot/releases/tags/vX.Y.Z --jq .immutable`，确认返回 `true`。

发布前的容器只能验收本地安装。在隔离机补测[控制台升级](../../docs/upgrade.md#从控制台升级-agent)：

1. 用支持升级的旧 Agent 接入新版中心。记录数据库 ID、流量、待传进度和 ocserv 主进程 PID。
2. 先阻断节点到 GitHub API 的访问，提交升级。确认操作失败且 Agent PID 未变。
3. 恢复网络，确认上次操作已结束后重新升级。核对临时服务日志、备份、新版心跳和补传进度。数据库 ID 和 ocserv PID 应保持不变。

## 本地回归

使用 [go.mod](../../go.mod) 指定的工具链，在仓库根目录运行安装脚本和常规 Go 测试：

```sh
CI=true timeout 30s bash tests/install.sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
```

另有两个 chroot 用例需要 root。只在允许免密 sudo 的隔离 Linux 环境运行：

```sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -exec 'sudo -n' -run '^TestAcceptance(Commands|Target)$' ./agent ./ocserv
```
