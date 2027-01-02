[部署手册](deploy.md) / 从源码打包与许可

# 从源码打包与许可

若只需部署已发布的版本，直接按[准备发布包](deploy.md#准备发布包)下载 DEB 或 RPM 即可。

## 构建安装包

在 Debian/Ubuntu 构建机准备 Go `1.26.0` 或更高版本（见 [go.mod](../go.mod)）、POSIX `sh`、`dpkg-deb` 和 `rpmbuild`（`rpm` 包）。运行许可核验还需要 `rpm2cpio` 和 `cpio`。自建或分发修改版时，请先按下一节设置 `SOURCE_URL`。

在构建机的源码根目录运行[打包脚本](../deploy/package.sh)：

| 构建目标 | 命令 |
| --- | --- |
| 正式版（双架构） | `sh deploy/package.sh 0.1.3` |
| 候选版（双架构） | `sh deploy/package.sh 0.1.3-rc.2` |
| 仅构建本机架构 | `sh deploy/package.sh 0.1.3-rc.2 "$(dpkg --print-architecture)"` |

每个架构只编译一次，`dist/` 生成双端 DEB、RPM 和本次构建的 `SHA256SUMS`。RPM 的 `Version-Release` 将 `0.1.3-rc.2` 写作 `0.1.3-0.rc.2`，正式版写作 `0.1.3-1`，Epoch 为 0。修改已发布的包须递增项目版本或 RC 序号，不能复用同一标签。

DEB 候选版文件名保留发布版本号（如 `ocservpilot-server_0.1.3-rc.2_amd64.deb`），控制头的 `Version` 为 `0.1.3~rc.2`。两种格式和控制台均按 RC 数字序号递增，同版本正式版高于所有 RC。

## 许可证与对应源码

自 2026-12-31 起，本源码树采用 [AGPL-3.0-only](../LICENSE)；此前按 Apache-2.0 发布的版本（含 `v0.1.2`）保留原授权。两种格式的 `/usr/share/doc/ocservpilot-{server,agent}/` 均附带 `copyright`（注明对应源码地址）、`LICENSE`、[第三方许可](../THIRD_PARTY_NOTICES.md)及各依赖许可原文。

当前[验收与发布工作流](../.github/workflows/acceptance.yml)额外生成离线源码包 `ocservpilot-<版本>-source.tar.gz` 与同名 `.sha256`（`SHA256SUMS` 只包含四个 DEB 和四个 RPM）：

1. 在构建机运行 `sha256sum -c ocservpilot-<版本>-source.tar.gz.sha256`，确认输出 `OK`。
2. 解压源码包（内含构建与部署脚本、前端静态资源及 `vendor/` 下的 Go 依赖）。
3. 进入解压目录，运行 `sh deploy/package.sh <版本>` 重新构建安装包。

> [!NOTE]
> [v0.1.2](https://github.com/GentleKingson/ocserv-pilot/releases/tag/v0.1.2) 及更早版本没有独立的 `-source.tar.gz` 归档包，请下载对应标签的 Source code 并按 `go.mod`、`go.sum` 获取依赖。

分发或通过网络运行修改版时需满足以下要求：

- 保留原始版权与许可声明，在修改过的文件中显著标明改动与日期。
- 通过网络分发二进制或安装包时，在同一位置免费提供对应版本的完整源码（含实际修改、依赖与构建脚本，切勿混入线上数据库、密码或 Token）。
- 通过网络运行修改版时，向所有远程交互用户显著提供免费获取该运行版本对应源码的入口。打包时设置 `SOURCE_URL`（不含空白字符的 HTTP/HTTPS 地址）只会更新包内的 `copyright` 文件，不能替代面向远程 Web 用户的源码下载入口。
