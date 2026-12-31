[部署手册](deploy.md) / 从源码打包与许可

# 从源码打包与许可

若只需部署已发布的版本，直接按[准备发布包](deploy.md#准备发布包)下载 DEB 即可。

## 构建安装包

准备 Go `1.26.0` 或更高版本（见 [go.mod](../go.mod)）、POSIX `sh` 与 `dpkg-deb`。自建或分发修改版时，请先按下一节设置 `SOURCE_URL`。

在构建机的源码根目录运行[打包脚本](../deploy/package.sh)：

| 构建目标 | 命令 |
| --- | --- |
| 正式版（双架构） | `sh deploy/package.sh 0.1.2` |
| 候选版（双架构） | `sh deploy/package.sh 0.1.2-rc.1` |
| 仅构建本机架构 | `sh deploy/package.sh 0.1.2 "$(dpkg --print-architecture)"` |

完成后 `dist/` 目录会生成对应 DEB 与 `SHA256SUMS`。

候选版文件名保留发布版本号（如 `ocservpilot-server_0.1.2-rc.1_amd64.deb`），写入 DEB 控制头的 `Version` 字段则为 `0.1.2~rc.1`（可用 `dpkg-deb -f <文件名> Version` 查看）。`dpkg` 与[控制台升级 Agent](upgrade.md#从控制台升级-agent) 均按 `0.1.1 < 0.1.2~rc.1 < 0.1.2~rc.2 < 0.1.2` 排序。

## 许可证与对应源码

自 2026-12-31 起，本源码树采用 [AGPL-3.0-only](../LICENSE)；此前按 Apache-2.0 发布的版本（含 `v0.1.2`）保留原授权。两个 DEB 的 `/usr/share/doc/ocservpilot-{server,agent}/` 均附带 `copyright`（注明对应源码地址）、`LICENSE`、[第三方许可](../THIRD_PARTY_NOTICES.md)及各依赖许可原文。

当前[验收与发布工作流](../.github/workflows/acceptance.yml)额外生成离线源码包 `ocservpilot-<版本>-source.tar.gz` 与同名 `.sha256`（`SHA256SUMS` 只包含四个 DEB）：

1. 在构建机运行 `sha256sum -c ocservpilot-<版本>-source.tar.gz.sha256`，确认输出 `OK`。
2. 解压源码包（内含构建与部署脚本、前端静态资源及 `vendor/` 下的 Go 依赖）。
3. 进入解压目录，运行 `sh deploy/package.sh <版本>` 重新构建安装包。

> [!NOTE]
> [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/releases/tag/v0.1.2) 及更早版本没有独立的 `-source.tar.gz` 归档包，请下载对应标签的 Source code 并按 `go.mod`、`go.sum` 获取依赖。

分发或通过网络运行修改版时需满足以下要求：

- 保留原始版权与许可声明，在修改过的文件中显著标明改动与日期。
- 通过网络分发二进制或 DEB 时，在同一位置免费提供对应版本的完整源码（含实际修改、依赖与构建脚本，切勿混入线上数据库、密码或 Token）。
- 通过网络运行修改版时，向所有远程交互用户显著提供免费获取该运行版本对应源码的入口。打包时设置 `SOURCE_URL`（不含空白字符的 HTTP/HTTPS 地址）只会更新 DEB 内的 `copyright` 文件，不能替代面向远程 Web 用户的源码下载入口。
