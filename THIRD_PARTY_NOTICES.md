# OcservPilot 第三方许可

第三方代码和静态资源保留原作者的版权与许可。下表链接指向源码树；由[打包脚本](deploy/package.sh)构建的 DEB 将对应文件平铺安装于 `/usr/share/doc/ocservpilot-server/` 或 `/usr/share/doc/ocservpilot-agent/`。

| 组件 | 许可 | 随包文件 |
| --- | --- | --- |
| Go 标准库与运行时、`golang.org/x/crypto`、`golang.org/x/sys` | BSD-3-Clause | `Go.LICENSE` |
| `modernc.org/sqlite` 驱动 | BSD-3-Clause | `SQLite.LICENSE` |
| SQLite、`github.com/google/uuid`、`modernc.org/{libc,mathutil,memory}`、`go-humanize`、`go-isatty`、`go-strftime`、`bigfft` 等 | 公有领域、BSD、MIT 等 | `SQLite.THIRD-PARTY.md`，含驱动上游汇总的版权、许可全文与继承声明 |
| Chart.js 4.5.1 | MIT | [Chart.LICENSE.md](server/static/Chart.LICENSE.md) |
| Chart.js 内嵌的 `@kurkle/color` 0.3.2 | MIT | [Color.LICENSE.md](server/static/Color.LICENSE.md) |
| Lucide 图标及源自 Feather 的图标 | ISC、MIT | [Lucide.LICENSE.md](server/static/Lucide.LICENSE.md) |

依赖版本见 [go.mod](go.mod)。`SQLite.THIRD-PARTY.md` 第 1 节与附录同时列出了上游测试与可选组件。[对应源码包](docs/source.md#许可证与对应源码)的 `vendor/` 目录包含全部 Go 依赖源码和原始许可。`ocserv`、`occtl` 与反向代理由部署者另行安装。

登录页日景图基于 NASA Earth Observatory 的 Blue Marble 地形图和云层纹理制作，作者与原图出处见[登录页设计说明](DESIGN.md#登录页)。
