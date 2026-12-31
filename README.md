<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="server/static/brand/wordmark-dark.svg">
    <img src="server/static/brand/wordmark-light.svg" width="320" alt="Ocserv Pilot">
  </picture>
</h1>

<p align="center">
  ocserv 多节点管理控制台
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="docs/deploy.md">部署手册</a> ·
  <a href="docs/upgrade.md">升级</a> ·
  <a href="docs/troubleshooting.md">排错</a> ·
  <a href="https://github.com/GentleKingson/ocserv-pilot/releases">下载</a>
</p>

用 OcservPilot，你可以在同一个控制台查看多个 ocserv 节点的在线连接和实时速率，按用户查询流量，也可以单独断开某条连接。

每个节点上的 Agent 主动通过 HTTPS 连接中心（Server），无需额外开放入站端口。连不上中心时，Agent 继续在本地采集，恢复连接后自动补传流量和连接日志。

## 快速开始

下面用 Caddy 为中心配置 HTTPS，再接入第一台节点。如果中心已经在运行，可以直接[接入节点](#接入第一台节点)。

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

在控制台打开「节点」，点击「添加节点」。输入节点名称，例如「香港」，复制弹窗中的完整安装命令。

> [!WARNING]
> 命令中包含节点 Token，弹窗关闭后就无法再次查看。请只在可信终端执行，不要把命令贴到聊天窗口或工单里。

如果 ocserv 的主配置文件不在 `/etc/ocserv/ocserv.conf`，请先在命令中[指定实际路径](docs/install.md#一键安装时的断线-hook)。

在运行 ocserv 的服务器上执行安装命令。如果安装程序提示需要手动接入断线 Hook，请按[配置断线 Hook](docs/node.md#配置断线-hook)操作。

回到「节点」，看到「最后心跳」更新，就说明节点已接入。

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
