<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="server/static/brand/wordmark-dark.svg">
    <img src="server/static/brand/wordmark-light.svg" width="320" alt="Ocserv Pilot">
  </picture>
</h1>

<p align="center">
  自托管的 ocserv 中文控制台
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="docs/deploy.md">部署手册</a> ·
  <a href="docs/upgrade.md">升级</a> ·
  <a href="docs/troubleshooting.md">排错</a> ·
  <a href="https://github.com/GentleKingson/ocserv-pilot/releases">下载</a>
</p>

OcservPilot 面向自托管 ocserv 的个人和小团队。一位管理员就能在同一个控制台管理多台节点。

假设一位用户的手机和电脑分别连到了两个节点。你可以在同一页查看两条连接的速率，单独断开其中一条，也可以查这位用户本月的总用量。

中心（Server）提供控制台。每台 ocserv 主机运行一个 Agent，主动通过 HTTPS 上报数据、领取命令。节点无需为 Agent 开放入站端口。

两端各用一个本地 SQLite 数据库。即使暂时连不上中心，Agent 也会继续采集。连接恢复后，Agent 会自动补传流量和连接日志。

## 快速开始

下面用 Caddy 为中心配置 HTTPS，再接入第一台节点，验证流量统计。如果中心已经在运行，可以直接[接入节点](#接入第一台节点)。

### 准备主机

两端支持 Debian 12/13 和 Ubuntu 22.04/24.04（`amd64`、`arm64`）。一键安装需要 systemd、Bash、sudo、curl、Python 3 和系统 CA 证书。

- 中心：将域名解析到这台主机，确保 Caddy 能使用 TCP 80 和 443。[同机部署](docs/deploy.md#同机部署)时，先检查 ocserv 是否占用了这些端口。
- 节点：在宿主机上安装并启动 ocserv，启用 `use-occtl`。节点须能通过 HTTPS 访问中心。VPN 账号、认证和证书仍由你管理。

### 安装中心

如果你已经有反向代理，请改用[跳过 Caddy 的安装命令](docs/install.md#使用已有的反向代理)。

在中心主机的交互终端运行以下命令，把 `pilot.example.com` 换成你的域名：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com
```

脚本会安装最新正式版。按提示回车，等终端提示设置管理员密码时，再输入两次密码。输入时屏幕上不会显示任何字符。

Caddy 签发证书后，用浏览器打开你的中心地址（例如 `https://pilot.example.com`），用刚才设置的密码登录。

### 接入第一台节点

在 ocserv 主机上查询在线用户：

```sh
sudo occtl --json show users
```

只要命令执行成功，即使列表为空也可以继续。

在控制台打开「节点」，点击「添加节点」。给节点起个名字，例如「香港」，然后复制弹窗中的完整命令。

> [!WARNING]
> 命令中包含节点 Token，弹窗关闭后就无法再次查看。请只在可信终端执行，不要把命令贴到聊天窗口或工单里。

脚本默认检查 `/etc/ocserv/ocserv.conf`。如果主配置在别处，请先[指定路径](docs/install.md#一键安装时的断线-hook)。

在 ocserv 主机上执行刚复制的命令。如果已有断线脚本，还需[把两个脚本串联起来](docs/node.md#已有断线脚本)，让 Agent 也能收到断线通知。

回到「节点」。看到「最后心跳」更新，说明 Agent 已连上中心。

### 核对第一条连接

1. 用 VPN 客户端连接刚接入的节点，通过 VPN 下载一个文件。保持连接，等 Agent 采样一次（默认每 10 秒一次）。
2. 打开「活跃连接」，按用户名找到这条连接。上传和下载以用户为准，下载文件时应看到「下载」一栏的数值增加。
3. 断开 VPN，等下一轮历史同步（默认每 60 秒一次）。在「连接日志」中输入完整用户名，点击「查询」。找到刚断开的连接，展开「详情」，对比「采样累计」和「断开上报」。

例如，最后一次采样时已下载 95 MB，断开时共下载 100 MB，Agent 就会**补记 5 MB**。如果差值为负，Agent 会保留差值供排查，不会扣减流量。

采样失败或断线通知丢失都可能影响统计结果，因此不建议用这些数据计费。

如果能看到在线连接，却查不到断线记录，请在节点运行 `sudo ocpilot doctor agent`，再[检查断线队列](docs/troubleshooting.md#断线后没有记录怎么办)。没有在线用户时，诊断会跳过 TUN 检查。

## 下一步

- 查本月用量：点击「总览」中的「本月流量」。在「流量分析」输入完整用户名，保留「全部节点」，点击「查询」查看每天的[上传和下载量](docs/reference.md#如何核对流量)。
- 处理异常连接：在「活跃连接」断开单条连接，或断开该用户在所选节点上的全部连接。在「运维」查看结果、解封 IP 或重载 ocserv 配置。
- 维护节点：在「节点」查看心跳和时钟偏差、[轮换 Token](docs/troubleshooting.md#token-丢失或认证失败怎么办)或[升级 Agent](docs/upgrade.md#从控制台升级-agent)。
- 管理服务：[手动安装 DEB](docs/deploy.md#准备发布包) · [配置 HTTPS](docs/server.md#配置-https-反向代理) · [卸载并保留数据](docs/uninstall.md)

> [!NOTE]
> 本文介绍 `main` 分支的功能。`v0.1.2` 尚未提供[节点运行状态和「活跃连接」的诊断详情](docs/troubleshooting.md#节点和连接诊断)。

## 构建与验收

使用 [go.mod](go.mod) 指定的 Go 工具链，在仓库根目录运行 `CGO_ENABLED=0 go build .`。前端资源随程序编译，无需安装 Node.js。要生成安装包，请看[从源码打包](docs/source.md)。

[v0.1.2 的验收记录](https://github.com/GentleKingson/ocserv-pilot/actions/runs/52961866893)覆盖上述四个系统和两种架构，使用 [ocserv-pkg](https://github.com/GentleKingson/ocserv-pkg) 提供的包。发行版自带的 ocserv 包需另行验证。参见[本地回归与发布验收](tests/acceptance/README.md)。

## 许可证

Copyright © 2026 GentleKingson。自 2026-12-31 起，本源码树的原创代码按 [AGPL-3.0-only](LICENSE) 授权，不提供担保。此前按 Apache-2.0 发布的版本（包括 [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/blob/v0.1.2/LICENSE)）保留原授权。

参见[第三方许可](THIRD_PARTY_NOTICES.md)和[对应源码的获取与提供方式](docs/source.md#许可证与对应源码)。
