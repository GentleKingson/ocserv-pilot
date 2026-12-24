<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="server/static/brand/wordmark-dark.svg">
    <img src="server/static/brand/wordmark-light.svg" width="320" alt="Ocserv Pilot">
  </picture>
</h1>

用 `occtl` 能快速查看一台 ocserv 的当前连接。想知道某个用户连在哪几台机器上、这个月用了多少流量，或昨天断线前发生了什么，就需要把各节点的数据汇总并留存。

OcservPilot 为个人和小团队提供自托管 Web 控制台。中心（Server）汇总各节点（Agent）的在线状态和历史流量，两端使用同一份 Go 代码，分别安装独立程序，各自使用本地 SQLite。

## 控制台

| 页面 | 可以做什么 |
| --- | --- |
| 总览 | 查看在线节点、用户和连接数，比较实时速率、今日与本月流量，回看 24 小时趋势 |
| 节点 | 注册节点，查看各节点状态、连接数、心跳和时钟偏差，轮换或吊销 Token，确认新数据库 ID |
| 活跃连接 | 跨节点筛选连接，查看累计流量和速率，按连接或用户名踢出 |
| 流量分析 | 按节点、用户和时段查询，查看小时、日、月汇总和排行 |
| 连接日志 | 回查近 30 天的断线记录，对比采样累计值和断线最终值 |
| 运维 | 查看封禁列表，解除指定 IP 封禁，执行 `occtl reload`，跟踪命令结果 |

## 工作方式

```text
浏览器 ─────── HTTPS ──┐
                        ├─ Caddy / Nginx ── Server ── SQLite
SQLite ── Agent ─ HTTPS ┘
            ↑
          Spool ← 断线 Hook ← ocserv
```

- **部署简单**。各角色程序内嵌前端和 SQLite，无需外部数据库、消息队列或前端构建工具。
- **节点主动外连**。Agent 通过 HTTPS 上报并领取命令，无需开放入站端口。中心断网期间继续采集，恢复后补传流量和连接日志。
- **批量采集**。每 10 秒一次性查询在线用户，再读取各 TUN 接口计数。断线 Hook 把最终计数写入本地队列（Spool），Agent 据此补齐正差额。
- **最小权限**。Agent 以普通账户运行，sudo 仅授权采集和受限运维两个入口。只读采集成功时保持静默，运维和拒绝记录照常保留。

## 适用范围

适合由一名管理员维护多台 ocserv，集中监控、分析用量和处理连接。管理员负责 VPN 账号、认证、证书和 ocserv 服务。Agent 一键首装可备份并添加断线 Hook。采集故障可能漏记，断线校正只补不扣，统计用于运维，不用于计费。

目标平台为 Linux `amd64` / `arm64`，覆盖 Debian 12/13 和 Ubuntu 22.04/24.04。主机使用 systemd，节点原生安装 ocserv。

v0.1.0 已通过 [ocserv-pkg](https://github.com/GentleKingson/ocserv-pkg) 构建的 [ocserv 1.6.0](https://github.com/GentleKingson/ocserv-pilot/actions/runs/49185218938) 和 [ocserv 1.6.1](https://github.com/GentleKingson/ocserv-pilot/actions/runs/49140730748) 兼容性验收，两版本均覆盖上述八种平台组合。其他 ocserv 版本及发行版官方仓库构建尚未验证。日常验收结果见 [GitHub Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml)。

## 快速开始

将域名解析到中心主机，开放 TCP 80、443。运行以下命令，选择 Server，按提示输入域名并设置管理员密码。默认安装或复用 Caddy 提供 HTTPS，Server 仍只监听回环地址。脚本从最新稳定 Release 下载并校验 DEB，启动服务并设置开机自启。

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
```

可在命令末尾追加 `-s -- server --domain pilot.example.com` 指定域名。自管代理时在菜单选否，或追加 `-s -- server --skip-caddy`，再按[部署手册](docs/deploy.md#配置-https-反向代理)配置 HTTPS。

证书签发后访问中心 HTTPS 地址。登录后在「节点」添加节点，复制 Agent 命令到运行 ocserv 的主机执行。轮换 Token 后复制新的更新命令。命令含明文凭据，请保护剪贴板和终端历史。服务启动后在「节点」确认心跳。

默认安装最新正式版，真机验收可[指定 RC](docs/deploy.md#安装候选版)。从 v0.1.1 起，Server 发布包支持生成 Agent 安装和 Token 更新命令。已有 v0.1.0 实例请按[升级步骤](docs/deploy.md#先升级-server再升级-agent)先升级 Server，再升级 Agent。[一键安装说明](docs/deploy.md#一键安装)包含 CLI、指定版本、Hook 备份和重复执行规则。

## 手动安装

### 1. 下载 DEB

在 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应角色和架构的 DEB 与 `SHA256SUMS`，按[部署手册](docs/deploy.md#准备发布包)核对摘要。以下以 0.1.1 为例。首装不会自动启动或启用服务。

### 2. 部署 Server

```sh
sudo apt install ./ocservpilot-server_0.1.1_$(dpkg --print-architecture).deb
sudo -u ocservpilot-server ocpilot admin reset-password
sudo ocpilot doctor server
sudo systemctl enable --now ocservpilot-server
```

按[部署手册](docs/deploy.md#部署中心)配置 HTTPS 反向代理。登录后在「节点」创建节点，记下数字 ID，立即保存只显示一次的 Token。

### 3. 接入 Agent

```sh
sudo apt install ./ocservpilot-agent_0.1.1_$(dpkg --print-architecture).deb
sudoedit /etc/ocservpilot/agent.json
```

填入中心 HTTPS 地址、节点 ID 和 Token，按[节点接入步骤](docs/deploy.md#接入节点)配置断线 Hook 并使其生效，然后启动服务。

```sh
sudo systemctl enable --now ocservpilot-agent
```

「节点」出现首次心跳后，运行 `sudo ocpilot doctor agent` 检查采集和同步。

## 开发、测试与许可

```sh
CGO_ENABLED=0 go build .
CGO_ENABLED=0 go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
```

升级、卸载与排错见[部署手册](docs/deploy.md)。开发者可按[验收指南](https://github.com/GentleKingson/ocserv-pilot/blob/main/tests/acceptance/README.md)手动验收并查看各环境日志。

项目采用 [Apache License 2.0](LICENSE)。内嵌 Chart.js 的许可见 [Chart.LICENSE.md](server/static/Chart.LICENSE.md)。
