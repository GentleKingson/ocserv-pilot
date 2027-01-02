[部署手册](deploy.md) / 升级服务

# 升级服务

升级必须先完成中心（Server），再逐台升级节点（Agent），否则旧中心可能拒绝新 Agent 上报的字段。安装脚本、APT 和 DNF 不会自动升级 GitHub 发布包；双端在服务运行期间均拒绝直接覆盖安装。中心只指定目标版本，节点按本机安装格式和架构选包，目标发布须包含相应附件。

EL 手动升级时，按下文停服并备份后，用 `sudo dnf install ./实际文件名.rpm` 代替对应的 `apt install`，其余启动及诊断步骤相同。两端远程升级均在停服前用 `rpm -U --test` 检查本地事务，依赖不满足时请手动处理。EL 排错时将下文的 `dpkg --audit` 换成 [RPM 配置检查](troubleshooting.md#rpm-配置检查)。

升级前先记录各节点的数据库 ID、小时流量和待传同步情况。

## 升级中心

### 从控制台升级 Server

主分支的 Server 安装包提供「检查更新」。旧版没有这个入口时，先[手动升级中心](#手动升级中心)至包含该功能的发布版。自动升级要求使用包内的 systemd 单元、默认配置文件和默认数据库 `/var/lib/ocservpilot/server/server.db`，中心主机需能访问 GitHub API 与发布文件。

登录后首次打开控制台时，中心自动检查正式版。页面保持可见时，每 15 分钟读取一次中心的检查结果。所有页面共享 6 小时缓存；查询失败时保留上次提醒，30 分钟后可重试。无人打开控制台时不会定时访问 GitHub。自动检查只提醒，不会下载安装包或重启服务。

1. 展开侧栏，在底部版本号旁点「新版 v…」或「检查更新」立即查询。侧栏收起时和手机上，菜单按钮的蓝点表示有新版。默认检查正式版；勾选「包含候选版（RC）」后，按发布版本顺序选择正式版和 RC 中的更高版本。
2. 核对版本和更新说明后点击「确认升级至…」。中心只接受本仓库不可变发布，独立服务再次校验版本、`SHA256SUMS`、包名和架构。下载或校验失败时中心继续运行。
3. 校验通过后中心短暂停服，节点继续采集。服务将配置与整个数据库目录备份到仅 `root` 可访问的 `/var/backups/ocservpilot-server.*/server.tar`，再安装、启动并执行 `doctor server`。备份含敏感数据，卸载后仍保留，请在确认稳定后自行清理。
4. 保持弹窗打开，控制台会等待中心恢复，收到成功回执且运行版本匹配后自动刷新。关闭弹窗不会取消任务，重新点击「检查更新」可查看进度。确认侧栏版本、历史流量及节点补传正常后再升级 Agent。

若升级失败或 20 分钟内未确认结果，先不要重复提交。在中心主机检查升级服务、包状态与诊断结果：

```sh
sudo systemctl status ocservpilot-server-upgrade.socket
sudo journalctl -u 'ocservpilot-server-upgrade@*' -u ocservpilot-server -b --no-pager
sudo dpkg --audit
sudo ocpilot doctor server
```

若备份或安装失败，服务会尝试启动仍配置完整的原包或新包。若 `dpkg --audit` 报告包未配置完整，需在中心主机手动修复。升级程序不会自动回滚已迁移的数据库。

### 手动升级中心

1. 在中心主机[下载并校验新版 Server 包](deploy.md#准备发布包)。
2. 停止中心服务，备份 `/etc/ocservpilot/server.json` 与 `/var/lib/ocservpilot/server/`（保留属主、权限及 `-wal`、`-shm` 文件）：

```sh
sudo systemctl stop ocservpilot-server
```

3. 在中心主机的新包目录安装 DEB、启动服务并运行诊断（以下以升级至 `0.1.2` 为例）：

```sh
sudo apt install ./ocservpilot-server_0.1.2_$(dpkg --print-architecture).deb
sudo systemctl start ocservpilot-server
sudo ocpilot doctor server
```

首次启动会自动迁移数据库。确认 `doctor server` 全部 `[通过]`，登录控制台看到侧栏底部显示新版本号且历史流量完好后，再逐台升级节点。

## 从控制台升级 Agent

升级目标固定为中心当前版本，按发布版本顺序（`0.1.2 < 0.1.3-rc.2 < 0.1.3-rc.3 < 0.1.3`）单向递增，可在正式版与候选版（RC）之间向上升级。安装期间 Agent 暂停采集，`ocserv` 与在线 VPN 连接照常运行。

启用控制台升级需同时满足三项条件，否则节点隐藏升级按钮或显示「需手动升级」，需改走[手动升级](#手动升级-agent)：

- 节点在线，且当前版本低于中心版本。
- 双端均为注入了发布版本号的正式或候选构建，且 Agent 使用默认数据库路径 `/var/lib/ocservpilot/agent/agent.db`。
- 节点主机能通过 HTTPS 访问 `api.github.com`、`github.com` 和 `release-assets.githubusercontent.com`，且 `/var/backups/` 与 `/var/cache/` 空间充足。

> [!NOTE]
> 只支持升级到正式版的旧版 Agent 在中心运行新版 RC 时也会显示升级按钮，但命令下发后会被节点拒绝。首次升向 RC 时，请手动安装新版 DEB，或先通过控制台升至支持 RC 目标的正式版。

升级步骤：

1. 在控制台「节点」页点击目标节点版本号旁的「升级」，核对节点名与目标版本后点击「确认升级」。
2. Agent 必须在任务创建后 60 秒内启动临时升级服务，下载与安装本身不受 60 秒限制。
3. 在「运维 → 操作记录」查看进度：中心在 15 分钟内同时收到安装成功回执与目标版本心跳后，状态变为「成功」。核对数据库 ID 与补传正常后再升级下一台。

### 校验与本地备份

升级程序只接受 `GentleKingson/ocserv-pilot` 的 GitHub [不可变发布](https://docs.github.com/en/code-security/supply-chain-security/understanding-your-software-supply-chain/immutable-releases)，核对预发布标记（RC 必须标为预发布，正式版不得标为预发布）、`SHA256SUMS` 摘要及包名、版本和架构，RPM 还核对 Epoch 与 Vendor，不使用独立 GPG 签名。查询失败、限流或校验未通过时，原 Agent 保持运行。

校验通过后，临时单元 `ocservpilot-agent-upgrade` 停止 Agent，将配置、数据库目录和断线队列打包至 `/var/backups/ocservpilot-agent.*/agent.tar`（仅 `root` 可读），再用 `dpkg` 或 `rpm` 安装并启动新版。备份含节点 Token，卸载或清除软件包后仍会保留，确认稳定后请自行清理。

### 排查「状态未知」

任务创建满 15 分钟仍未确认终态时，操作记录会显示「状态未知」。先不要重复提交升级，在节点主机检查升级日志、包状态与诊断结果：

```sh
sudo journalctl -u ocservpilot-agent-upgrade -u ocservpilot-agent -b --no-pager
sudo dpkg --audit
sudo ocpilot doctor agent
```

若备份或安装出错但原包仍配置完整，升级脚本会自动拉起服务；若 `dpkg --audit` 提示包未完成配置，需在节点手动修复。程序不会自动回滚可能已迁移的数据库，手动恢复时请保留断线队列中新增的事件文件。

## 手动升级 Agent

1. 在节点主机[下载并校验新版 Agent 包](deploy.md#准备发布包)。
2. 停止 Agent 服务，备份配置、数据库目录（含 `-wal`、`-shm`）与断线队列：

```sh
sudo systemctl stop ocservpilot-agent
```

3. 在节点主机的新包目录安装 DEB、启动服务并运行诊断（将 `0.1.2` 换成目标版本）：

```sh
sudo apt install ./ocservpilot-agent_0.1.2_$(dpkg --print-architecture).deb
sudo systemctl start ocservpilot-agent
sudo ocpilot doctor agent
```

确认 `doctor agent` 通过且控制台「节点」页显示新版心跳，核对数据库 ID 与流量同步正常后再升级下一台。
