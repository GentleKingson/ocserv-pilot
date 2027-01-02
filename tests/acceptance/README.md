# OcservPilot 隔离验收与发布流程

> [!TIP]
> 只验证代码改动而不发版时，在 GitHub [Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml) 选择 **Run workflow**，填入高于上一正式版的版本号（不带 `v`，首个 RPM 候选版填 `0.1.3-rc.2`）。手动触发即使选了标签也不会创建 Release；开发机日常自测见[本地回归](#本地回归)。

| 触发方式 | 版本输入或标签示例 | 验收范围与结果 |
| --- | --- | --- |
| 手动 `quick`（默认） | `0.1.3-rc.2` | 16 组容器，不发布 |
| 手动 `full` | `0.1.3-rc.2` | 16 组容器和 8 组虚拟机，不发布 |
| 推送候选版标签 | `v0.1.3-rc.2` | 24 组全通过后创建预发布（Prerelease），`Latest` 不变 |
| 推送正式版标签 | `v0.1.3` | 24 组全通过后创建正式发布并设为 `Latest` |

日常回归选 `quick`。修改 RPM 脚本、systemd、网络或 SELinux 相关行为后，推送标签前先选 `full`。构建产物保留 30 天。

`v0.1.2` 和 `v0.1.3-rc.1` 无 RPM。`0.1.3-rc.2` 的 DEB 从 `0.1.2` 升级，RPM 测首装和同版本重装。之后的 `0.1.3` 候选版和正式版须有较低的不可变 RPM 候选版作为基线，缺包即失败。正式版已有 RPM 后，两种格式均从上一正式版升级。

## 发布候选版与真机验收

首次发布 RPM 正式版前，须先发布带 RPM 的 RC，完成下文的跨版本和混合部署验收。上一正式版已有 RPM 后，可直接验收并发布正式版；涉及数据库迁移、特权操作或安装升级变更时，建议先发布 RC 做真机验证。

1. 在开发机核对待发布提交，打 RC 标签并推送（序号从 `1` 起，不带前导零）：

```sh
git tag v0.1.3-rc.2 <提交SHA>
git push origin refs/tags/v0.1.3-rc.2
```

2. 等待 Actions 完成 24 组验收并生成预发布页面。
3. 在隔离真机按[安装候选版](../../docs/install.md#安装候选版)执行命令（脚本标签与 `--version` 均设为 `0.1.3-rc.2`），确认密码输入不回显、两次输入不一致后可重跑恢复、控制台可登录、节点接入后心跳与断线记录正常。
4. 如需修复，保留已推送标签，提交修复后递增 RC 序号重新验收。

## 发布正式版

在开发机核对待发布提交，打正式版标签并推送：

```sh
git tag v0.1.3 <提交SHA>
git push origin refs/tags/v0.1.3
```

工作流按正式版本号重新编译、打包并执行完整验收（不复用 RC 包），全部通过后创建正式 Release 并更新 `Latest`；两类发布的变更日志均从上一正式版开始对比。

## 流水线阶段

1. `build` 解析升级基线，固定 `GentleKingson/ocserv-pkg` 的 `1.6.1-3`。运行[安装回归](../install.sh)、Go 测试与特权单测，归档含 `vendor/` 的源码和摘要。[打包脚本](../../deploy/package.sh)生成四个 DEB、四个 RPM 和 `SHA256SUMS`，[许可核验](../licenses.sh)检查源码、许可及两种格式的二进制一致性。
2. `container` 在 amd64 和 arm64 原生运行器上用 Podman 验收 Debian 12/13、Ubuntu 22.04/24.04、Rocky Linux 9/10 和 AlmaLinux 9/10。容器共享 Ubuntu 内核，无法验证 EL 原生 SELinux 策略和系统重启。
3. `vm` 在 `full` 或标签推送时并行运行 8 组 [QEMU 虚拟机](vm.sh)，覆盖上述四种 EL 环境的双架构。两层校验同一份[构建清单](../check-packages.sh)，使用[固定镜像](images)、相同的 [RPM 输入](rpm-input.sh)和[业务断言](guest.py)，包括 Caddy 反代和已有站点保留。
4. `release` 仅在推送 `v*` 标签且 `build`、`container`、`vm` 全部通过后运行，是唯一具备 `contents: write` 权限的任务。复核标签提交 SHA 与产物摘要后，发布八个安装包、`SHA256SUMS`、对应源码包及其 `.sha256`。

单组失败不会中断其余环境，可在失败任务中查看阶段耗时、异常类型和 `guest.py` 行号。临时运行器抖动可用 **Re-run failed jobs** 重试；改动代码后须发起新的工作流。严禁导出容器镜像、原始业务日志、密码或 Token。

## 隔离验收范围

### DEB 和 RPM 生命周期与权限边界

- 在空机安装当前 Agent，装包完成后立即中断。核对原命令能恢复、换节点或去掉首装版本时拒绝。保留数据卸载再重装，核对原数据库 ID 不变、首装许可已撤销、页面没有安装入口，许可与 sudoers 不一致时诊断报错。
- 容器与虚拟机从 [Agent 内置清单](../../agent/ocserv.sha256) 核对 `ocserv-pkg`，再通过回环 HTTPS 分发。验证非法输入、目录锁、摘要不符、APT 缓存锁与重复请求。
- 登录临时中心，从控制台提交首装。Agent 记录任务后停止中心，核实真实装包后 Agent PID 不变、`ocserv.service` 未启动且未启用。重启 Agent，再恢复中心，核对原命令 ID 的成功回执从未确认变为已确认，页面显示「已安装，待配置」。
- 在隔离节点准备受信任的 `localhost` 证书、本机 `plain` 账号和 IPv4 转发。确认没有配置入口，再运行 `bash install.sh authorize-configure` 补授权限。核对证书域名不符、Nginx 占用 443 时预检被拒。改用 4443 预检 `198.51.100.0/24` 分流配置，核对原厂配置未变、服务未启动。修改原件后确认启动被拒且人工编辑仍在。恢复原件，重新预检并引用新预检 ID 确认首次启动，核对私有备份和客户端收到的 DNS、路由，此时仍未启用自启。
- 在 `client` 网络命名空间用 OpenConnect 上传、下载各 ≥512 KiB。Agent 采集到双向流量后，引用启动命令 ID 单独确认开机自启，核对网页和 systemd 状态。断开客户端，核对 Hook 事件、断线审计和双端小时账本。停服并禁用自启，恢复原厂配置和转发设置后再清除 Agent，核对配置授权已清理且 ocserv 保留。EL 虚拟机重启后再次检查未自启。
- 更新清单时同时核对标签构建产物和发布附件的文件名、SHA-256 和包元数据。当前清单对应 [1.6.1-3 标签构建](https://github.com/GentleKingson/ocserv-pkg/actions/runs/53102924625)，不能直接用下载站的 `SHA256SUMS` 替代。
- 首装后确认服务未自动启动；以服务账户初始化密码、启动中心、经 HTTPS 登录并创建节点；启动 Agent 绑定世代后，在独立 `client` 网络命名空间用 OpenConnect 建立隧道并双向传输 ≥512 KiB 数据，核对 TUN 计数、断线 Hook 环境变量、Spool 权限、正负差额结算和双端同步结果。
- 校验运行中覆盖安装被 `preinst` 拒绝且原进程 PID 不变。首版验证停服同版本重装；后续版本从上一正式版制造离线积压数据后，按先 Server、后 Agent 顺序升级到候选包，核对配置、自启状态、数据库文件、节点世代与离线补传结果。
- 校验未传 `HOOK_DETACHED=yes` 或未解除 Hook 时拒绝卸载，以及保留数据卸载重装后的历史连续性；从控制台提交按会话断开命令，核对连接断开、`privileged execute` 审计日志与状态回传；扫描 `journald`、中心数据库和 Nginx 日志确认无密码与明文 Token 泄漏，并测试两角色独立 `apt purge`。
- 校验升级目录锁、文件属主与权限、已安装 `sudoers` 和 Hook 与当前提交模板指令一致。分别在无连接（确认跳过 TUN 检查）与有连接（确认身份字段和 TUN 计数可读）下运行 `doctor`。以 `ocservpilot` 实测 `users`、`status`、`bans` 三项采集及非法输入拒绝分支，按 `sudo` PID 核对 `journald` 中三次采集均无 `COMMAND=` 成功记录及 `pam_unix(sudo:session)` 日志，且同账户拒绝对照可见（日志不可读、格式异常或缺少对照直接失败）。

### Tuner 只读验收

容器与 VM 都通过 [tuner-input.sh](tuner-input.sh) 准备 v0.2.2 的原始发布清单、签名与本机架构归档。隔离节点在首启实连和断线入账后、清理前执行：

1. 单独授权安装和服务调优。通过回环 HTTPS 分别提供错误签名、原始签名，核对前者没有安装二进制，后者通过安装和 `doctor agent`。
2. 临时移开启动保护，核对仅可诊断。放回后重新诊断；确认共享主机拒绝整机网络请求。
3. 先预览服务，再授权专用主机并预览整机网络。两次都核对采样中的心跳、双端报告、预算与参数范围，确认主配置、内核参数和 ocserv PID 不变。卸载 Agent 后检查许可清除、恢复服务和启动保护保留。

本地 `go test ./agent ./server -run TestTuner` 另覆盖空操作、预算不足、排队后撤权、回执重传和过期。以上检查不涉及远程写入或事务回滚。

### 安装与卸载脚本

清除双端后，两层均运行当前提交的 [install.sh](../../install.sh)（正式版经 `releases/latest` 解析，RC 显式指定 `--version`）：

- 中心在开启回显的伪终端中运行 `curl | sudo -n bash` 与 `--skip-caddy`，校验密码隐藏、退出后终端属性恢复、确认密码不一致报错、无终端拦截、中断重跑恢复与幂等重跑。
- 节点按指定版本接入，核对断线 Hook 追加、服务自启、首次心跳、普通重跑幂等性，以及 `--update-token` 轮换后的新心跳和世代保持。
- 一键卸载依次覆盖无终端、取消确认、重复卸载、先卸载后清除与直接 `--purge`；确认手写配置保留、卸载前已在线连接断开时不再调用旧 Hook、存在待传文件时拒绝清除、手工遗留账户不被误删而新建专属账户与安装清单被清理，且同机 Server 进程与世代不变。

### 隔离与重启恢复

> [!WARNING]
> `setup.sh` 和 `guest.py` 会修改系统包、证书信任根、Nginx 和网络命名空间，只允许在一次性容器或虚拟机内运行，切勿在真实主机执行。

[容器编排脚本](container.sh)使用 Podman `--systemd=always`、私有 cgroup v2 命名空间和独立桥接网络，映射 `/dev/net/tun`，退出时清理容器、临时镜像和工作目录。两层均在隔离环境内将 `github.com` 解析到 `127.0.0.1`，由自签 CA 与回环 Nginx 分发候选包和 `SHA256SUMS`，保留脚本自身的 TLS、摘要和包元数据校验。

EL 容器先由 root 检查 `sudo-policy`（采集命令授权），再由服务账户检查 `sudo-account`。两步都可能经过 PAM。仅当 PAM 明确报无法读取认证信息且 `/etc/shadow` 属于 root、权限为 `0000` 时，验收脚本才在一次性容器内改为仅 root 可读的 `0400`，并重复失败的检查。`sudo-policy-recovered` 或 `sudo-account-recovered` 表示对应复查通过。两项检查都必须通过，虚拟机和安装包不做此调整。

虚拟机优先使用 KVM，不可用时使用 TCG。断线结算同步后启用双端自启，保存状态摘要，再重启虚拟机。验收要求启动 ID 变化、重启前后 SELinux 均为 Enforcing。重建临时网络后，不手动启动 Server 或 Agent，检查两者已自启、配置和数据库文件标识、世代、流量与审计记录保持一致，且中心心跳时间在本次启动后继续更新，再继续卸载与安装脚本验收。

## 发布后验证远程升级

首个 RPM 正式版放行前，用 `v0.1.3-rc.2` 和下一不可变 RC 做以下检查。分别用 DEB 中心接 RPM 节点、RPM 中心接 DEB 节点。重启后确认 EL 仍为 Enforcing；在压缩开启和关闭时核对真实隧道上下行及断线补记，并验证重载和解除 IPv4 封禁。升级时确认各端下载本机格式的安装包。

发版前须在仓库启用[不可变发布](../../docs/upgrade.md#校验与本地备份)。发布后在开发机将 `vX.Y.Z` 换成目标标签，检查不可变标记：

```sh
gh api repos/GentleKingson/ocserv-pilot/releases/tags/vX.Y.Z --jq .immutable
```

确认输出 `true` 后，在隔离测试机先补测[中心升级](../../docs/upgrade.md#从控制台升级-server)。从已带「检查更新」的旧版发起，核对正式版和 RC 的选择、备份内容、`doctor server`、控制台自动刷新后的运行版本与历史流量。阻断下载时，原中心 PID 应保持不变。首次发布该功能时先手动安装，待有更高版本再测跨版本升级。

然后补测真实 GitHub 链路下的 [Agent 升级](../../docs/upgrade.md#从控制台升级-agent)：

1. 用支持远程升级的旧版 Agent 接入新版中心，记录数据库 ID、小时流量、待传进度和 `ocserv` 主进程 PID。
2. 阻断节点到 `api.github.com` 的访问并提交升级，确认操作失败且原 Agent PID 未变。
3. 恢复网络，等上次操作终态确认后重新提交升级，核对 `ocservpilot-agent-upgrade` 日志、`/var/backups/` 备份、新版心跳与补传进度；数据库 ID 和 `ocserv` PID 应保持不变。

## 本地回归

在开发机仓库根目录使用 [go.mod](../../go.mod) 指定的工具链运行安装脚本回归与常规 Go 测试：

```sh
CI=true timeout 30s bash tests/install.sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
```

两条命令退出码均为 `0` 且各包输出 `ok` 表示常规回归通过。

另有两个 `chroot` 用例需要 `root`，只在配置了免密 `sudo` 的隔离 Linux 环境运行：

```sh
CI=true CGO_ENABLED=0 timeout 60s go test -count=1 -timeout=50s -exec 'sudo -n' -run '^TestAcceptance(Commands|Target)$' ./agent ./ocserv
```

输出 `agent` 与 `ocserv` 两包 `ok` 表示特权用例通过。
