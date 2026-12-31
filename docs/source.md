# 从源码打包

[返回部署手册](deploy.md)

如果只想部署已发布的版本，请直接[下载 DEB](deploy.md#准备发布包)。

## 构建安装包

准备 Go 1.26.0 或更高版本、`sh` 和 `dpkg-deb`。在源码根目录运行[打包脚本](../deploy/package.sh)。自建发行版请先设置下节的 `SOURCE_URL`。

| 目标 | 命令 |
| --- | --- |
| 正式版 | `sh deploy/package.sh 0.1.2` |
| 候选版 | `sh deploy/package.sh 0.1.2-rc.1` |
| 只构建本机架构 | `sh deploy/package.sh 0.1.2 "$(dpkg --print-architecture)"` |

默认在 `dist/` 生成四个 DEB 和校验和文件。候选版文件名保留发布版本，例如 `ocservpilot-server_0.1.2-rc.1_amd64.deb`。用 `dpkg-deb -f 文件名 Version` 查看时，包内版本为 `0.1.2~rc.1`。

dpkg 按 `0.1.1 < 0.1.2~rc.1 < 0.1.2~rc.2 < 0.1.2` 排序。[从控制台升级 Agent](upgrade.md#从控制台升级-agent) 也遵循此顺序。

## 许可证与对应源码

本源码树采用 [AGPL-3.0-only](../LICENSE)。此前按 Apache-2.0 发布的版本（含 v0.1.2）仍适用原许可。两个 DEB 的 `/usr/share/doc/ocservpilot-角色/copyright` 列出源码地址，同目录附带[第三方声明](../THIRD_PARTY_NOTICES.md)和许可全文。

当前[发布工作流](../.github/workflows/acceptance.yml)额外提供 `ocservpilot-版本-source.tar.gz` 和同名 `.sha256`。用 `sha256sum -c 文件名.sha256` 校验后解压。包内包含构建和安装脚本、前端资源及 `vendor/` 下的 Go 依赖。进入解压目录，用对应版本运行 `sh deploy/package.sh 版本` 重新打包。`SHA256SUMS` 只覆盖 DEB。

旧版如 [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/releases/tag/v0.1.2) 没有这个独立源码包。请下载该标签的 Source code，按 `go.mod` 和 `go.sum` 获取依赖。

分发修改版时保留许可与版权声明，显著标明修改及日期。通过网络分发二进制时，在下载处一并提供对应源码，不另收费。通过网络运行修改版时，向所有远程交互用户显著提供免费获取该版本对应源码的入口。源码应包含实际修改、依赖和必要脚本，不要包含线上数据库、密码或 Token。

自建发行版请在打包时设置 `SOURCE_URL` 为用户可访问的完整源码下载地址，否则脚本按官方 Release 地址生成链接。该地址只写入 DEB 的 `copyright` 文件。修改版运营者需另行向远程交互用户显著提供源码下载入口，不能只在安装包内注明地址。
