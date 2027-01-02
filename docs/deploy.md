# OcservPilot 部署手册

首次部署请从首页[快速开始](../README.md#快速开始)开始。

> [!TIP]
> 中心已运行且使用一键脚本时，直接[从控制台接入节点](install.md#从控制台接入节点)。若刚以 `--skip-caddy` 装完中心，前往[配置 HTTPS 反向代理](server.md#配置-https-反向代理)。

| 任务 | 章节 |
| --- | --- |
| 一键部署 | [安装中心](install.md#安装中心) · [从控制台接入节点](install.md#从控制台接入节点) |
| 新主机 | [仅接入 Agent](install.md#新主机先接入-agent) · [从控制台首装 ocserv](install.md#从控制台首装-ocserv) · [首次配置与启动](install.md#首次配置与启动) · [在节点本机首装](install.md#在节点本机首装-ocserv) |
| 手动部署 DEB 或 RPM | [准备发布包](#准备发布包) → [手动部署中心](server.md) → [手动接入节点](node.md) |
| 接入已有环境 | [使用已有反向代理](server.md#配置-https-反向代理) · [串联已有断线脚本](node.md#串联已有断线脚本) |
| 性能调优 | [授权安装 Tuner、快速诊断与只读预览](install.md#诊断与预览性能调优) |
| 升级、排错与下线 | [升级服务](upgrade.md) · [诊断与排错](troubleshooting.md) · [卸载与清除数据](uninstall.md) |
| 运行与数据参考 | [命令与路径](reference.md) · [核对流量](reference.md#核对流量) · [数据保留](reference.md#数据保留) |
| 源码构建与发布 | [从源码打包与许可](source.md) · [隔离验收与发布流程](../tests/acceptance/README.md) |

## 准备发布包

一键安装与控制台升级会自动下载并校验本机安装包。中心与节点可以使用不同包格式。默认接入不安装或替换 `ocserv`。主分支另支持在明确授权的新主机上[从控制台首装](install.md#从控制台首装-ocserv)。EL 节点可按 [ocserv-pkg](https://github.com/GentleKingson/ocserv-pkg) 的说明准备匹配系统大版本的 `ocserv` 和 EPEL 依赖。Pilot 自身的 RPM 在 EL 9/10 共用。RHEL 9/10 需自行配置订阅软件源，未纳入自动验收。

1. 在目标主机确认架构：Debian/Ubuntu 运行 `dpkg --print-architecture`（`amd64` 或 `arm64`）；Rocky Linux/AlmaLinux 9/10 运行 `uname -m`（`x86_64` 或 `aarch64`）。
2. 从 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应角色与架构的 DEB 或 RPM 及同版本的 `SHA256SUMS`。RPM 示例以计划发布的 `v0.1.3-rc.2` 为例，须先确认附件存在。项目未提供独立的 DNF 仓库或 RPM 签名。
3. 将文件放入目标主机的同一空目录，进入该目录校验摘要：

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

确认待安装文件均输出 `OK`。手动首装不会自动启动服务，后续前往[手动部署中心](server.md)或[手动接入节点](node.md)。

## 同机部署

同机同时运行双端时，先安装 Server，再安装相同版本的 Agent。

两端使用独立的系统账户（`ocservpilot-server` 与 `ocservpilot`）和独立数据目录，仅 `ocservpilot` 获得受限 `sudo` 授权。同机 Agent 仍须通过证书有效的 HTTPS 域名访问中心，不能直连回环 HTTP 端口。安装前先确认反向代理与 `ocserv` 未占用同一监听地址和端口。

## 升级与卸载

升级必须先完成 [Server 升级](upgrade.md#升级中心)，再[从控制台](upgrade.md#从控制台升级-agent)或[手动](upgrade.md#手动升级-agent)逐台升级 Agent。

[卸载](uninstall.md)默认保留配置、Token 与数据库；执行永久清除前，先确认待传数据已同步至中心。
