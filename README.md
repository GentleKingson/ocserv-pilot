<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="server/static/brand/wordmark-dark.svg">
    <img src="server/static/brand/wordmark-light.svg" width="320" alt="Ocserv Pilot">
  </picture>
</h1>

<p align="center">
  自托管 ocserv 多节点运维控制台
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="docs/deploy.md">部署手册</a> ·
  <a href="docs/upgrade.md">升级</a> ·
  <a href="docs/troubleshooting.md">排错</a> ·
  <a href="https://github.com/GentleKingson/ocserv-pilot/releases">下载</a>
</p>

OcservPilot 集中展示多台 `ocserv` 节点的在线连接、实时速率与服务状态，支持按用户和时段核对流量，并在控制台直接断开连接、解除 IPv4 封禁或重载配置。

节点上的 Agent 主动通过 HTTPS 连接中心（Server）上报数据并领取命令，无需开放入站端口。中心暂不可达时，Agent 继续在本地采集，恢复连接后自动补传小时流量和连接日志。

## 快速开始

> [!TIP]
> 中心已在运行可跳至[接入第一台节点](#3-接入第一台节点)。中心主机已有 Nginx 或 Caddy 时，改用[跳过 Caddy 的安装命令](docs/install.md#使用已有反向代理)。

### 1. 准备主机

双端支持 Debian 12/13 与 Ubuntu 22.04/24.04（`amd64`、`arm64`）。一键安装需要 `systemd`、`bash`、`sudo`、`curl`、`python3` 和系统 CA 证书。

主分支新增 Rocky Linux、AlmaLinux 9/10（`x86_64`、`aarch64`）RPM 构建。`v0.1.2` 和 `v0.1.3-rc.1` 没有 RPM；首次验收目标是 `v0.1.3-rc.2`。在正式版提供 RPM 前，请先核对发布附件，再按[候选版说明](docs/install.md#安装候选版)指定版本，不要直接使用下方默认安装命令。

- 中心主机已将域名解析到本机，TCP 80 和 443 端口可供 Caddy 签发证书。[同机部署](docs/deploy.md#同机部署)时，先确认 `ocserv` 未占用这两个端口。
- 节点主机已在宿主机启动 `ocserv` 并启用 `use-occtl = true`，能够通过 HTTPS 访问中心域名。VPN 账号、认证与证书仍由原节点自行管理。

主分支另支持[新主机先接入 Agent](docs/install.md#新主机先接入-agent)。这需要中心、安装脚本和 Agent 都支持空机接入，旧版本仍须先启动 `ocserv`。

### 2. 安装中心

在中心主机的交互终端执行以下命令，将 `pilot.example.com` 换成你的域名：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com
```

脚本默认安装最新正式版。按终端提示回车，等出现密码提示后输入两次管理员密码，输入过程不显示字符。Caddy 签发证书后，在浏览器打开 `https://pilot.example.com` 登录控制台。

### 3. 接入第一台节点

在控制台打开「节点」，点击「添加节点」，输入名称（如 `hk-edge-01`）并复制弹窗中的安装命令。

> [!WARNING]
> 安装命令包含仅显示一次的节点 Token，弹窗关闭后无法再次查看。只在可信终端执行，不要把命令发到聊天窗口或工单。

若 `ocserv` 主配置文件不在 `/etc/ocserv/ocserv.conf`，先按[自定义主配置路径](docs/install.md#配置断线-hook)调整命令末尾参数。

在节点主机执行安装命令。若终端提示检测到已有脚本或附加配置，按[配置断线 Hook](docs/node.md#配置断线-hook)手动串联。

回到控制台「节点」页，看到「最后心跳」更新，节点就已接入。

## 常用指南

| 场景 | 说明与入口 |
| --- | --- |
| 核对用户流量 | 点击「总览」的「本月流量」，在「流量分析」按完整用户名查看每日上传与下载，统计口径见[核对流量](docs/reference.md#核对流量) |
| 处置连接与封禁 | 在「活跃连接」查看详情或断开会话；在「运维」查看命令回执、解除 IPv4 封禁或重载配置 |
| 维护节点与凭据 | 在「节点」检查心跳、运行状态与时钟偏差，执行[轮换 Token](docs/troubleshooting.md#token-丢失或认证失败)或[升级 Agent](docs/upgrade.md#从控制台升级-agent) |
| 手动部署与下线 | [手动安装 DEB 或 RPM](docs/deploy.md#准备发布包) · [配置 HTTPS 反向代理](docs/server.md#配置-https-反向代理) · [卸载与清除数据](docs/uninstall.md) |

> [!NOTE]
> 本文档对应 `main` 分支。已发布的 `v0.1.2` 尚未包含[节点运行状态、连接详情弹窗及统一 IPv4 口径](docs/troubleshooting.md#节点状态与连接详情)。

## 构建与验收

使用 [go.mod](go.mod) 指定的 Go 工具链，在仓库根目录运行 `CGO_ENABLED=0 go build .` 即可编译（前端资源已内嵌，无需 Node.js）。生成 DEB 和 RPM 见[从源码打包与许可](docs/source.md)。

[v0.1.2 验收记录](https://github.com/GentleKingson/ocserv-pilot/actions/runs/52961866893)覆盖上述四个系统与两种架构，使用 [ocserv-pkg](https://github.com/GentleKingson/ocserv-pkg) 构建的软件包；发行版自带的 `ocserv` 包需另行验证。详见[隔离验收与发布流程](tests/acceptance/README.md)。

## 许可证

Copyright © 2026 GentleKingson。自 2026-12-31 起，本源码树的原创代码按 [AGPL-3.0-only](LICENSE) 授权，不提供担保。此前按 Apache-2.0 发布的版本（含 [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/blob/v0.1.2/LICENSE)）保留原授权。

参见[第三方许可](THIRD_PARTY_NOTICES.md)与[许可证与对应源码](docs/source.md#许可证与对应源码)。
