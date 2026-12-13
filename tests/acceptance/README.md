# OcservPilot 验收指南

## 本地回归

准备 [go.mod](../../go.mod) 指定的 Go 工具链和可用的回环网络，在源码根目录运行与 CI 相同的核心回归。

```sh
CGO_ENABLED=0 go test -count=1 -timeout=50s -skip '^TestAcceptance' ./...
```

只检查控制台时可运行以下用例。它通过 HTTP 处理器覆盖登录、六页渲染、节点创建、命令及结果确认。

```sh
CGO_ENABLED=0 go test -count=1 -timeout=50s ./server -run '^TestAdmin$'
```

## 手动运行八环境验收

1. 在 [Actions → OcservPilot 隔离验收](https://github.com/GentleKingson/ocserv-pilot/actions/workflows/acceptance.yml) 点击 **Run workflow**，选择待测分支或标签。
2. 在 `ocserv_version` 填写 `ocserv-pkg` 正式版标签（如 `1.6.1`），留空则统一使用最新正式版。启动工作流。
3. 查看 `lock`。核心回归通过后，[工作流](../../.github/workflows/acceptance.yml)锁定版本，优先从此前的正式版升级。没有正式版时尝试 [report.py](report.py) 指定的基线。没有可安装基线时只演练同版升级，跨版结果为 `UNVERIFIED`。
4. 等待 `gate` 汇总。Debian 12/13、Ubuntu 22.04/24.04 各跑两种架构。八个独立 Runner 各启动一台虚拟机，amd64 用 KVM，arm64 用 TCG。

`setup.sh` 和 `guest.py` 会改变网络、证书、配置和服务，仅在隔离虚拟机中执行。更新[镜像清单](images)时核对官方摘要，原始版本见 [ocserv-pkg 清单](https://github.com/GentleKingson/ocserv-pkg/blob/4fcd137c018889ea7e7072831c66587c4ae0cb89/tests/acceptance/images)。

## 判定与产物

以 `gate` 为准。八个环境都通过才算成功。缺少环境或最终出现 `FAIL`、`BLOCKED`、`UNVERIFIED` 都会导致整体验收失败。

仅下载连接故障或缺少 KVM 设备等明确的环境故障可换新 Runner 重跑一次。脚本要求阶段为 `runner`、`package`、`image` 或 `boot`，状态为 `BLOCKED` 且退出码为 75。校验失败、产品错误和证据缺失直接排查首轮结果。

在运行页的 **Artifacts** 下载以下产物，保留期均为 30 天。

| 产物 | 用途 |
| --- | --- |
| `summary` | 从 `summary.json` 定位失败环境和阶段，`junit.xml` 供测试报告工具读取 |
| `vm-系统-架构-次数` | 每轮的脱敏 `report.json` 和六页截图，按架构和轮次复查 |

## 复核结果

- **安装与权限**。按[部署手册](../../docs/deploy.md)复核同机隔离、升级、保留数据卸载与重装、两端诊断、sudo 授权与 PAM 日志。
- **真实连接**。`guest` 记录真实链路。核对 occtl 和断线字段、TUN 方向、短连接及重连。流量数组依次为上传、下载，`ratio` 为有符号差额除以已计值，未采样时为 `null`。压缩下载和重连用相同可压缩内容比较。
- **受控用例**。`controlled` 在目标机执行静态 Go 测试，chroot 内的记录器统计特权调用。复查断网补传、迟到断线、命令过期、重复投递和目标变化。
- **浏览器**。经 HTTPS 核对总览趋势与 10 秒刷新、节点时钟与 Token 轮换、活跃连接累计与速率、流量跨日聚合和排行、连接日志差额、运维列表与结果。跨日数据由历史同步接口构造。
- **运维操作**。仅使用可丢弃的测试连接和封禁，逐项检查按连接及用户名踢出、解除指定 IP 封禁、`occtl reload` 的实际效果与日志。只保存脱敏证据。
