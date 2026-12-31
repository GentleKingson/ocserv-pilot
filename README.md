<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="server/static/brand/wordmark-dark.svg">
    <img src="server/static/brand/wordmark-light.svg" width="320" alt="Ocserv Pilot">
  </picture>
</h1>

<p align="center">
  面向个人和小团队的 ocserv 自托管 Web 控制台，用于集中查看多节点连接、留存历史流量和执行受限运维。
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#架构与原理">架构与原理</a> ·
  <a href="#功能一览">功能一览</a> ·
  <a href="docs/deploy.md">部署手册</a> ·
  <a href="https://github.com/GentleKingson/ocserv-pilot/releases">版本发布</a>
</p>

## 为什么用 OcservPilot

在单台服务器上，用 `occtl` 就能很快查到当前在线用户。可一旦同时维护两三台 ocserv，想知道某个用户连在哪几台机器、这个月用了多少流量，或者昨天断线前发生了什么，单靠命令行就很难拼全。

OcservPilot 用一套中文 Web 控制台把这些分散信息收拢到一起：各节点运行轻量 Agent，持续把在线状态、小时流量和断线记录同步到中心 Server。两端出自同一份 Go 代码，各自使用本地 SQLite，不依赖外部数据库或消息队列。

## 功能一览

| 页面 | 主要用途 |
| --- | --- |
| 总览 | 查看在线节点、用户与连接数，观察最近 10 分钟的实时速率，从今日或本月流量进入流量分析 |
| 节点 | 注册主机，查看状态、连接数、心跳和时钟偏差，[远程升级 Agent](docs/deploy.md#从控制台升级-agent)，轮换或吊销 Token，确认新数据库世代 |
| 活跃连接 | 跨节点筛选当前连接，查看累计流量和实时速率，按单条连接或用户名踢出 |
| 流量分析 | 按节点、用户与时间范围查询，展示小时、日、月汇总和用量排行 |
| 连接日志 | 回查近 30 天的断线记录，对照采样累计值与断线最终上报值 |
| 运维 | 查看并解除指定 IP 封禁，执行 `occtl reload`，跟踪命令执行结果 |

## 架构与原理

```text
Browser ----------------- HTTPS ---+
                                   v
                            [Caddy / Nginx] ---> [Server] <---> [SQLite]
                                   ^
[SQLite] <---> [Agent] -- HTTPS ---+
                  ^
                  |
               [Spool] <--- (disconnect hook) --- [ocserv]
```

- Server 和 Agent 均为独立二进制程序，内嵌前端页面与 SQLite，安装时不依赖外部数据库、消息队列或前端构建工具。
- Agent 仅通过 HTTPS 主动外连中心上报数据并领取命令，节点侧不用开放入站端口；中心短暂断网时节点照常在本地采集，恢复后自动补传。
- 采集器每 10 秒批量查询一次在线用户并读取对应 TUN 网卡计数；连接断开时，Hook 将最终计数写入本地 Spool，Agent 据此只补正差额、不回扣。
- Agent 以普通系统账户运行，sudo 仅放行只读采集、受限运维和 Agent 升级三个固定入口；常规采集成功时保持静默，不刷系统日志，运维动作和拒绝记录正常保留。

## 快速开始

开始前准备一台已解析域名并开放 TCP `80`、`443` 端口的中心主机，以及运行原生 `ocserv` 的节点主机。

### 第一步：部署中心（Server）

在中心主机执行一键安装脚本，交互菜单中选择 `Server`，按提示输入域名并设置管理员密码：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
```

脚本会自动下载并校验最新稳定版 DEB，默认安装或复用 Caddy 签发 HTTPS 证书（Server 仅监听回环地址），同时配置开机自启。

如果希望跳过菜单直接传参，或者改用已有的 Nginx 等反向代理，可以使用对应参数：

```sh
# 直接指定域名
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com

# 跳过自动配置 Caddy，自行配置 HTTPS 反代
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --skip-caddy
```

自管代理请按[配置 HTTPS 反向代理](docs/deploy.md#配置-https-反向代理)完成转发。

### 第二步：接入节点（Agent）

1. 等待证书签发后，用浏览器打开中心 HTTPS 地址并登录。
2. 进入「节点」页面添加节点，复制弹窗中生成的 Agent 安装命令。
3. 到运行 `ocserv` 的主机上执行该命令；服务启动后，回到「节点」页确认首次心跳上线。

后续轮换 Token 时，同样在「节点」页复制新生成的更新命令并在对应节点执行即可。

> [!WARNING]
> 弹窗生成的安装与轮换命令包含明文 Token，请仅在可信终端执行，避免留存在剪贴板、工单或日志中。

> [!TIP]
> 默认跟随最新正式版；真机验收可[指定候选版（RC）](docs/deploy.md#安装候选版)。从 `v0.1.0` 升级时，请先按[升级步骤](docs/deploy.md#先升级-server再升级-agent)升级 Server，再升级 Agent。命令行参数、Hook 备份与重复执行规则见[一键安装说明](docs/deploy.md#一键安装)。

## 手动安装

如果不想使用一键脚本，可以直接通过 DEB 包分步部署（以下以 `0.1.1` 为例，手动首装不会自动启动服务）。

### 1. 下载并校验安装包

从 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应角色与架构的 DEB 包和 `SHA256SUMS`，按[准备发布包](docs/deploy.md#准备发布包)核对校验和。

### 2. 安装并启动 Server

```sh
sudo apt install ./ocservpilot-server_0.1.1_$(dpkg --print-architecture).deb
sudo -u ocservpilot-server ocpilot admin reset-password
sudo ocpilot doctor server
sudo systemctl enable --now ocservpilot-server
```

接着按[部署中心](docs/deploy.md#部署中心)配置 HTTPS 反向代理。登录控制台后在「节点」页创建节点，记下节点 ID 并立即保存仅显示一次的 Token。

### 3. 安装并接入 Agent

```sh
sudo apt install ./ocservpilot-agent_0.1.1_$(dpkg --print-architecture).deb
sudoedit /etc/ocservpilot/agent.json
```

在配置中填入中心 HTTPS 地址、节点 ID 和 Token，再按[接入节点](docs/deploy.md#接入节点)配置断线 Hook 并使其生效，随后启动服务：

```sh
sudo systemctl enable --now ocservpilot-agent
```

「节点」页出现首次心跳后，运行 `sudo ocpilot doctor agent` 检查采集与同步状态。

## 适用范围与支持平台

- 适合场景：单管理员维护少量自托管 `ocserv` 节点，用于集中监控、用量分析与常规处置。
- 明确边界：不负责 VPN 账号管理、认证、证书或 `ocserv` 服务本身；Agent 一键首装会自动备份原配置并写入断线 Hook；采集异常时可能出现漏记，且断线校正只补不扣，统计面向运维排查，不用于计费。
- 运行环境：Linux `amd64` / `arm64`，支持 Debian 12/13 与 Ubuntu 22.04/24.04，主机使用 systemd 且节点原生安装 `ocserv`。
- 兼容验收：`v0.1.0` 已在全部 8 组平台组合上通过 [ocserv-pkg](https://github.com/GentleKingson/ocserv-pkg) 构建的 [ocserv 1.6.0](https://github.com/GentleKingson/ocserv-pilot/actions/runs/49185218938) 与 [ocserv 1.6.1](https://github.com/GentleKingson/ocserv-pilot/actions/runs/49140730748) 验收；其他 ocserv 版本及发行版官方仓库构建尚未验证。日常验收记录见 [GitHub Actions](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml)。

## 本地构建与文档索引

从源码构建并运行常规单元测试：

```sh
CGO_ENABLED=0 go build .
CGO_ENABLED=0 go test -count=1 -timeout=50s -skip '^TestAcceptance(Commands|Target)$' ./...
```

- [部署手册](docs/deploy.md)：反向代理配置、升级与卸载、常见排错及参数速查表
- [验收指南](tests/acceptance/README.md)：隔离环境下的真实权限、sudo 日志静默与 Hook 验收流程

## 许可证

Copyright © 2026 GentleKingson。OcservPilot 原创代码（Server、Agent、Web 前端和脚本）按 [GNU Affero General Public License 第 3 版](LICENSE)（`AGPL-3.0-only`，仅第 3 版）授权。你可以按该许可证使用、修改和再分发本软件。本软件不提供任何担保。

2026-12-31 起本源码树采用上述许可。此前已按 Apache-2.0 发布的版本（包括 [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/blob/v0.1.2/LICENSE)）保留原授权。第三方组件沿用[各自的许可](THIRD_PARTY_NOTICES.md)。

发布包的对应源码见同一 [Release](https://github.com/GentleKingson/ocserv-pilot/releases) 下的 `ocservpilot-版本-source.tar.gz`。分发二进制或通过网络提供修改版时，请阅读[源码提供说明](docs/deploy.md#许可证与对应源码)。
