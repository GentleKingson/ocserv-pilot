# OcservPilot 第三方许可

第三方代码和资源保留原作者的版权与许可。以下路径相对于源码根目录；两个 DEB 在 `/usr/share/doc/ocservpilot-角色/` 提供许可全文。

| 组件 | 许可 | 随包文件 |
| --- | --- | --- |
| Go 标准库和运行时、golang.org/x/crypto、golang.org/x/sys | BSD-3-Clause | `Go.LICENSE` |
| modernc.org/sqlite 驱动 | BSD-3-Clause | `SQLite.LICENSE` |
| SQLite、modernc.org/libc、mathutil、memory、google/uuid、go-humanize、bigfft 等 | 公有领域、BSD、MIT 等 | `SQLite.THIRD-PARTY.md`，含驱动上游汇总的版权、许可全文和继承声明 |
| Chart.js 4.5.1 | MIT | [Chart.LICENSE.md](server/static/Chart.LICENSE.md) |
| Chart.js 内嵌的 @kurkle/color 0.3.2 | MIT | [Color.LICENSE.md](server/static/Color.LICENSE.md) |
| Lucide 图标及源自 Feather 的图标 | ISC、MIT | [Lucide.LICENSE.md](server/static/Lucide.LICENSE.md) |

Go 模块的实际版本以 [go.mod](go.mod) 和构建目标为准。驱动的上游清单也列出测试和可选组件，详见其第 1 节与附录。发布源码包的 `vendor/` 包含 Go 模块源码和原始许可。ocserv、occtl 和反向代理由部署者另行安装。
