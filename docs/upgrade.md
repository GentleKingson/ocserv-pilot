# 先升级 Server，再升级 Agent

[返回部署手册](deploy.md)

旧中心可能拒绝新 Agent 上报的字段。先记录各节点的数据库 ID、小时流量和待传进度，再升级中心。安装脚本和 `apt upgrade` 都不会自动升级 GitHub 上的包。

## 升级中心

在中心[下载并校验新版包](deploy.md#准备发布包)，执行 `sudo systemctl stop ocservpilot-server`。备份[配置和数据目录](reference.md#默认安装路径)，保留属主、权限、数据库及伴随文件。

两端都拒绝在服务运行时覆盖安装。停服安装会保留配置和开机自启设置。以下以 `0.1.1` 升到 `0.1.2` 为例，在新包目录执行：

```sh
sudo apt install ./ocservpilot-server_0.1.2_$(dpkg --print-architecture).deb
sudo systemctl start ocservpilot-server
sudo ocpilot doctor server
```

首次启动会迁移数据库。登录确认节点和历史流量可见，再逐台升级 Agent。每台升级后核对数据库 ID、小时累计和补传进度。

## 从控制台升级 Agent

目标是 **Server 当前版本**。只允许升级到更高版本，包括 RC。例如 `0.1.2` 可以升到 `0.1.3-rc.1`，不能回到 `0.1.2-rc.1`。安装期间 Agent 暂停采集，ocserv 照常运行。

1. 确认节点能通过 HTTPS 访问 `api.github.com`、`github.com` 和 `release-assets.githubusercontent.com`，并为备份预留空间。
2. 在「节点」点击 Agent 版本旁的「升级」。核对节点名和版本，点击「确认升级」。Agent 必须在任务创建后 60 秒内开始执行，安装本身可以超过 60 秒。
3. 打开「运维 → 操作记录」。中心收到安装成功的回报和新版心跳后，才会显示成功。

**没有升级按钮？** 展开节点详情，检查节点是否在线、版本是否低于中心。旧 Agent 不支持远程升级、使用自定义数据库路径或开发构建时，请[手动升级](#手动升级-agent)。

**旧 Agent 拒绝 RC 目标？** 只支持升级到正式版的旧 Agent 也可能显示升级按钮。首次升级到 RC 时，请手动安装新版 DEB，或先通过控制台升到支持 RC 目标的正式版。

### 校验和备份

只接受 `GentleKingson/ocserv-pilot` 的[不可变发布](https://docs.github.com/en/code-security/supply-chain-security/understanding-your-software-supply-chain/immutable-releases)。RC 必须标为预发布，正式版则相反。程序核对 `SHA256SUMS`、包名、版本和架构，信任 GitHub 和发布者，不使用独立签名。查询失败、限流或校验失败时，Agent 继续运行。

校验通过后，systemd 临时服务停止 Agent，备份配置、数据目录和断线队列，再用 dpkg 安装并启动新版。`/var/backups/ocservpilot-agent.*/agent.tar` 含 Token 和连接数据，仅限 root 访问。卸载或清除软件包后备份仍在，确认正常后自行清理。

### 升级显示「状态未知」怎么办？

任务已下发，但从创建起满 15 分钟仍未确认结果。先在节点检查安装状态，不要重复提交：

```sh
sudo journalctl -u ocservpilot-agent-upgrade -u ocservpilot-agent -b
sudo dpkg --audit
sudo ocpilot doctor agent
```

备份或安装失败时，若包仍配置完整，升级程序会尝试恢复服务；包未配置完成时需手动修复。程序不会自动回滚数据库。恢复时请保留新增的断线事件。

## 手动升级 Agent

在节点[下载并校验 Agent 包](deploy.md#准备发布包)。执行 `sudo systemctl stop ocservpilot-agent`，备份配置、数据目录和断线队列，再安装：

```sh
sudo apt install ./ocservpilot-agent_0.1.2_$(dpkg --print-architecture).deb
sudo systemctl start ocservpilot-agent
```

等「节点」显示新版心跳，运行 `sudo ocpilot doctor agent`。确认补传正常后再处理下一台。
