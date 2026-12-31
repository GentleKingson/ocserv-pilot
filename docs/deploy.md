# OcservPilot 部署手册

首次部署请从[快速开始](../README.md#快速开始)读起。中心已在运行？直接[添加节点](install.md#从控制台接入节点)。

| 你要做什么 | 从这里开始 |
| --- | --- |
| 一键安装 | [安装中心](install.md) · [接入节点](install.md#从控制台接入节点) |
| 手动安装 DEB | [准备发布包](#准备发布包) → [部署中心](server.md) → [接入节点](node.md) |
| 沿用现有配置 | [使用已有的反向代理](install.md#使用已有的反向代理) · [保留原断线脚本](node.md#已有断线脚本) |
| 维护服务 | [升级与卸载](#升级与卸载) · [诊断与排错](troubleshooting.md) |
| 查数据和配置 | [流量计算](reference.md#如何核对流量) · [数据保留](reference.md#数据保留) · [命令和路径](reference.md) |
| 构建发布包 | [源码与许可](source.md) · [发布验收](../tests/acceptance/README.md) |

## 准备发布包

只有手动安装或手动升级才需要下载 DEB。

1. 在目标主机运行 `dpkg --print-architecture`，查看系统架构。
2. 从 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应架构的 Server 或 Agent 包，以及同一版本的 `SHA256SUMS`。
3. 把文件放在同一个空目录中，进入该目录运行：

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

确认每个要安装的文件都显示 `OK`。示例中的 `0.1.2` 要换成下载的版本。手动首装不会自动启动服务，继续[部署中心](server.md)或[接入节点](node.md)。

## 同机部署

先装 Server，再装同版本的 Agent。两端使用独立账户和数据目录，只有 Agent 获得受限 sudo 授权。即使同机，Agent 也要通过证书有效的 HTTPS 域名访问中心。先确认反向代理和 ocserv 没有占用同一监听地址和端口。

## 升级与卸载

- [升级](upgrade.md)：先升级中心，再[从控制台](upgrade.md#从控制台升级-agent)或[手动](upgrade.md#手动升级-agent)逐台升级节点。旧脚本安装的实例需自行迁移。
- [卸载](uninstall.md)：默认保留数据。准备永久下线时，先核对待传记录，再决定是否清除数据库。
