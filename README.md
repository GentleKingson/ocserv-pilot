# OcservPilot

OcservPilot 是面向个人和小团队的自托管 `ocserv` 多节点控制台，用于查看在线连接、统计流量和执行受限运维操作。中心（Server）和节点（Agent）共用一个 Go 二进制文件，各自使用本地 SQLite，无需外置数据库或前端构建链。

流量按 UTC 小时汇总，断线时只补记正差额。短时采集故障可能漏记，单向校正也可能使统计偏高，数据仅用于运维，不用于计费或财务结算。

## 控制台

| 页面 | 路径 | 功能 |
| --- | --- | --- |
| 总览 | `/` | 在线节点、去重用户数、连接数、实时上下行速率、今日和本月流量、最近 24 小时趋势 |
| 节点 | `/nodes` | 注册节点，查看状态、版本、心跳和时钟偏差，轮换或吊销 Token，确认数据库世代变更 |
| 活跃连接 | `/online` | 跨节点筛选和排序，查看单连接累计字节和速率，按连接或用户名踢出 |
| 流量分析 | `/traffic` | 按节点、用户和时间范围查询流量，查看小时、日、月汇总和排行 |
| 连接日志 | `/audits` | 查看最近 30 天已结束的会话，对比累计值、断线最终值和差额，排查异常原因 |
| 运维 | `/operations` | 查看 IP 封禁列表，解除指定 IP 封禁，执行 `occtl reload`，查看命令记录和结果 |

OcservPilot 不管理 VPN 账号、认证后端、证书或服务启停，不在线编辑 `ocserv.conf`，不提供限速、配额、计费、多管理员、RBAC 或远程 Shell。

## 架构与权限

```text
浏览器 ── HTTPS ──┐
                 ├─ Caddy / Nginx ── 127.0.0.1:8080 ── Server ── SQLite
各节点 Agent ─────┘
  ├─ 本地 SQLite 保存累计值和待传数据
  └─ 读取断线事件 ← Spool ← hook disconnect ← ocserv disconnect-script
```

- 每个节点运行一个 Agent，主动通过 HTTPS 上报心跳和最新快照，从响应领取命令，无需开放入站端口。中心不可达时继续采集，恢复后按版本（`revision`）分批补传小时桶和会话审计。重复上传不会重复计入流量。
- Agent 每 10 秒批量调用一次 `occtl --json show users`，以普通用户身份读取 TUN 的 sysfs 计数。断线 Hook 将事件原子写入本地 Spool，不访问数据库或网络；写入失败时记录脱敏错误并快速返回 0。
- Agent 以 `ocservpilot` 账户运行。[sudoers](deploy/sudoers/ocservpilot) 只授权 `privileged collect` 和 `privileged execute`，仅对只读采集关闭 sudo 成功日志和 PAM 会话，保留运维和拒绝日志。
- 单管理员无默认密码。中心用 bcrypt 保存密码哈希，登录 Cookie 启用 HttpOnly、Secure 和 SameSite=Strict，写操作校验 CSRF。中心仅保存节点 Token 的 SHA-256 哈希。
- 命令从创建起 60 秒内有效。Agent 用本地单调时钟扣除网络和排队耗时，执行前先持久化唯一标记，重复投递只回传状态。

## 环境与验证状态

目标平台为 Linux `amd64` / `arm64`，发行版为 Debian 12/13、Ubuntu 22.04/24.04。目标机需要 systemd、Bash、sudo 和系统 CA。中心用 Caddy 或 Nginx 终止 TLS；节点需原生安装 `ocserv`，启用 `use-occtl` 并使用默认控制套接字。

**四个发行版的真实连接和压缩容差仍待逐版实测。** 构建只验证编译，兼容性以 [M2 采集与断线验收](docs/m2-validation.md) 和[八环境隔离验收](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml)结果为准。

## 快速开始

### 1. 从源码打包

在源码根目录使用 Go 1.26.0 或更高版本运行：

```sh
sh deploy/package.sh
```

默认生成 `ocservpilot-linux-amd64.tar.gz` 和 `ocservpilot-linux-arm64.tar.gz`。只打包当前架构可运行 `sh deploy/package.sh "$(go env GOARCH)"`。将对应架构的包复制到目标机，核对来源和 SHA-256，解压到仅管理员可写的目录。以下安装命令均在各自的解压根目录执行。

### 2. 部署 Server

```sh
sudo bash deploy/install.sh install server
sudo -u ocservpilot-server /usr/local/bin/ocservpilot admin reset-password
sudo /usr/local/bin/ocservpilot doctor server
sudo systemctl enable --now ocservpilot-server
```

首次运行 `admin reset-password` 时按提示创建管理员。该命令禁止以 root 运行，后续重置会撤销全部旧登录。

Server 的 `listen` 只接受回环 IP 和非零端口。将所有路径原样反代到默认地址 `127.0.0.1:8080`，保留 Authorization 和 Cookie，禁用缓存及敏感头日志，请求体上限至少 4 MiB。以 Caddy 为例，将域名替换为实际域名：

```caddyfile
pilot.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

验证 HTTPS 证书链后登录控制台，在「节点」页创建节点，记下数字 `node_id` 并立即保存**只展示一次的 Token**。

### 3. 接入 Agent

```sh
sudo bash deploy/install.sh install agent
sudoedit /etc/ocservpilot/agent.json
```

将 `server` 设为中心 HTTPS 地址（如 `https://pilot.example.com`，不带子路径），填入数字 `node_id` 和 `token`，保留 `database`。配置文件权限要求为 `0600` 或 `0640`，安装后保留 `root:ocservpilot 0640`，让服务账户可读。不要把 Token 写入 URL、命令行或日志。

安装脚本不会修改 `ocserv.conf`。若尚无断线脚本，在 `/etc/ocserv/ocserv.conf` 中加入：

```ini
disconnect-script = /etc/ocservpilot/disconnect-hook
```

已有脚本时保留原入口，按[节点接入和诊断](docs/deploy.md#节点接入和诊断)手动串联。按目标版本手册使配置生效，再启动 Agent：

```sh
sudo systemctl enable --now ocservpilot-agent
```

等「节点」页出现首次心跳并绑定世代后，运行 `sudo /usr/local/bin/ocservpilot doctor agent`。无在线连接时，接入真实客户端后再检查 TUN 和连接字段。

**升级先 Server 后 Agent。** 旧库迁移、卸载和永久清除（`purge`）见[升级、卸载和清除](docs/deploy.md#升级卸载和清除)。

## CLI 与安装路径

| `ocservpilot` 子命令 | 调用方与用途 |
| --- | --- |
| `server`、`agent` | systemd 分别启动中心和节点服务 |
| `admin reset-password` | `ocservpilot-server` 账户初始化管理员或重置密码 |
| `doctor server`、`doctor agent` | root 运行本机诊断 |
| `hook disconnect` | ocserv 断线包装脚本调用 |
| `privileged collect`、`privileged execute` | Agent 通过 `sudo -n` 采集或执行受限操作 |

| 默认路径 | 用途 |
| --- | --- |
| `/usr/local/bin/ocservpilot` | 共用二进制文件 |
| `/etc/ocservpilot/{server,agent}.json` | 各角色配置 |
| `/etc/ocservpilot/disconnect-hook` | 断线包装脚本 |
| `/var/lib/ocservpilot/{server,agent}/` | 各角色独立的 SQLite 数据目录 |
| `/var/spool/ocservpilot/disconnect/` | 待消费的断线事件 |
| `/etc/sudoers.d/ocservpilot` | Agent 特权入口授权 |

## 开发与测试

在源码根目录静态构建并运行本地核心回归：

```sh
CGO_ENABLED=0 go build .
CGO_ENABLED=0 go test -count=1 -timeout=50s -skip '^TestAcceptance' ./...
```

`server/` 包含中心服务和控制台，`agent/` 负责采样、结算与同步，`ocserv/` 封装 occtl 和断线 Hook，`protocol/` 定义双端协议。`deploy/` 存放安装脚本与配置模板，`tests/acceptance/` 存放隔离验收脚本。

在 GitHub Actions 手动运行「OcservPilot 隔离验收」，覆盖四个系统和两种架构。虚拟机脚本会改动网络、证书和服务，仅在隔离环境执行，判定标准见[隔离验收](docs/deploy.md#隔离验收)。

## 文档与许可

- [部署和验收](docs/deploy.md)：安装、升级、卸载、`doctor` 排错与 sudo 日志核对。
- [MVP 技术方案](docs/mvp-plan.md)：统计口径、同步协议、安全设计与范围边界。
- [M2 采集与断线验收](docs/m2-validation.md)：上游源码依据和各发行版实测步骤。

项目采用 [Apache License 2.0](LICENSE)。内嵌 Chart.js 的许可见 [Chart.LICENSE.md](server/static/Chart.LICENSE.md)。
