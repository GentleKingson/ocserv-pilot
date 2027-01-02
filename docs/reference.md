[部署手册](deploy.md) / 命令、路径与统计参考

# 命令、路径与统计参考

## CLI 命令

在已安装任一角色的主机运行 `ocpilot --help` 查看可用命令。`server`、`agent` 和 `admin reset-password` 支持 `-config <路径>`；`doctor` 检查默认安装路径。

[同机部署](deploy.md#同机部署)时，`update-alternatives`（EL 上为 `alternatives`）自动模式优先将 `/usr/bin/ocpilot` 指向 Server（优先级 `20`），其次为 Agent（优先级 `10`）。双端版本不同时可直接调用 `/usr/bin/ocpilot-server` 或 `/usr/bin/ocpilot-agent`，子命令不变。

| 子命令 | 运行身份与用途 |
| --- | --- |
| `server`、`agent` | `systemd` 以 `ocservpilot-server`、`ocservpilot` 服务账户启动 |
| `admin reset-password` | `ocservpilot-server` 在交互终端初始化或重置管理员密码 |
| `doctor server`、`doctor agent` | `root` 执行 20 秒只读诊断，核验安装权限、数据库与连通性 |
| `hook disconnect` | `/etc/ocservpilot/disconnect-hook` 调用，以原子重命名写入本地断线队列 |
| `privileged collect`、`privileged execute` | Agent 通过 `sudo -n` 采集 `occtl` 数据或执行重载、解封、断开连接 |
| `privileged upgrade` | Agent 通过 `sudo -n` 校验升级请求并启动固定临时单元 `ocservpilot-agent-upgrade` |
| `privileged install-ocserv` | 仅限[授权的新主机](install.md#从控制台首装-ocserv)，从标准输入校验任务 ID、版本和单调截止时间，启动 `ocservpilot-ocserv-install` |
| `privileged configure-ocserv` | 仅限[单独授权的首装节点](install.md#首次配置与启动)，接收预检参数、首次启动引用或自启引用，不接受任意路径和命令 |
| `privileged tuner-ocserv` | 仅限[单独授权的节点](install.md#诊断与预览性能调优)，校验身份、单调截止时间、版本、范围和输入，仅支持安装、诊断和预览 |
| `upgrade-download` | 临时升级服务以 `root` 在私有目录调用，校验 GitHub 不可变发布并下载 `SHA256SUMS` 与本机格式的 Agent 包 |
| `server-upgrade-download` | 中心独立升级服务以 `root` 在私有目录调用，校验并下载本机格式的 Server 包 |

## 默认安装路径

| 路径 | 属主与组 | 权限 |
| --- | --- | --- |
| `/usr/bin/ocpilot-{server,agent}` | `root:root` | `0755` |
| `/etc/ocservpilot/server.json` | `root:ocservpilot-server` | `0640` |
| `/etc/ocservpilot/agent.json` | `root:ocservpilot` | `0640` |
| `/etc/ocservpilot/disconnect-hook` | `root:root` | `0755` |
| `/usr/share/ocservpilot-agent/upgrade-agent` | `root:root` | `0755` |
| `/usr/share/ocservpilot-server/upgrade-server` | `root:root` | `0755` |
| `/run/ocservpilot-server-upgrade.sock` | `root:ocservpilot-server` | `0660` |
| `/run/ocservpilot-server-upgrade.result` | `root:root` | `0644`（最近一次任务回执，主机重启后清除） |
| `/usr/share/doc/ocservpilot-{server,agent}/` | `root:root` | `0755`（内含 `0644` 版权、源码地址与第三方许可） |
| `/var/lib/ocservpilot/server/` | `ocservpilot-server:ocservpilot-server` | `0700` |
| `/var/lib/ocservpilot/agent/` | `ocservpilot:ocservpilot` | `0700` |
| `/var/spool/ocservpilot/disconnect/` | `root:ocservpilot` | `0770` |
| `/etc/sudoers.d/ocservpilot` | `root:root` | `0440` |
| `/etc/sudoers.d/ocservpilot-install` | `root:root` | `0440`（可选首装授权） |
| `/etc/ocservpilot/ocserv-install.json` | `root:root` | `0644`（可选首装许可与回执，不含 Token） |
| `/etc/sudoers.d/ocservpilot-configure` | `root:root` | `0440`（可选首次配置授权） |
| `/etc/ocservpilot/ocserv-configure.json` | `root:root` | `0644`（许可、预览及回执，不含私钥、账号口令或 Token） |
| `/etc/sudoers.d/ocservpilot-tuner` | `root:root` | `0440`（可选 Tuner 授权） |
| `/etc/ocservpilot/ocserv-tuner.json` | `root:root` | `0644`（中心地址、节点 ID 和授权范围，不含 Token） |
| `/usr/local/sbin/ocserv-tuner` | `root:root` | `0755`（独立工具，按需安装） |
| `/etc/systemd/system/ocserv-tuner-{recovery,qdisc,rollback@}.service`、`/etc/systemd/system/ocserv.service.d/80-ocserv-tuner-guard.conf` | `root:root` | `0644`（恢复单元与启动保护） |
| `/usr/lib/systemd/system/ocservpilot-{server,agent}.service` | `root:root` | `0644` |

## 周期与阈值

| 项目 | 周期或判定条件 |
| --- | --- |
| 消费断线队列 | Agent 启动时立即执行一次，此后每 2 秒扫描一次 |
| [空机接入](install.md#新主机先接入-agent) | 启动时及每 60 秒检查包与服务。确认等待部署时暂停连接、服务及封禁采集，心跳和历史同步照常，不判采集异常或缺样 |
| 在线采样、心跳、命令领取、速率汇总、实时页面刷新 | 每 10 秒（Agent 启动时在消费断线队列后立即采样一次） |
| 节点离线与采集异常 | 距最后有效心跳满 30 秒判为「离线」；心跳正常但连接快照满 30 秒未更新或本轮采集失败判为「采集异常」 |
| 同步小时流量与连接日志 | 启动后立即同步一次，此后每 60 秒；每轮最多连续发送 10 批（每批上限各 100 条） |
| 采集服务状态与封禁列表 | 启动时及此后每 60 秒；执行含 `unban` 的命令批次后即时补采封禁列表；满 90 秒未更新标为过期 |
| 消失连接异常结算 | 连续至少 3 次完整采样未找到该连接，且距首次消失已满 60 秒（采样失败或不完整快照不计为消失） |
| 运维命令有效期 | 自中心创建起 60 秒内须启动（含传输与排队）；已下发的 Agent 升级、ocserv 首装、首次配置和 Tuner 任务自创建起观察 15 分钟，超时不强停包事务。首启预览自生成起 5 分钟有效，Tuner 报告自任务创建起展示 5 分钟 |
| 清理过期记录 | Server 启动时及此后每 24 小时；Agent 每 24 小时 |

同步失败时，Agent 保留待传批次按周期重试；若中心或网关返回 HTTP `429`、`502`、`503`、`504` 与 `Retry-After`，历史同步在等待期内自动退避。

## 核对流量

### 实时速率与十进制单位

「总览」曲线展示采样间隔内的平均速率。中心每 10 秒将有效的汇总速率写入 SQLite，重启后仍可查看最近 10 分钟内已保存的数据点。停机或缺测时段留白，空心点表示部分数据，采集正常且无人在线时显示 `0 B/s`。统计累计用量请查看「流量分析」。

控制台按十进制单位显示流量与速率：`1 KB = 1,000 B`、`1 MB = 1,000,000 B`、`1 GB = 1,000 MB`，`1 MB/s` 表示每秒 `1,000,000` 字节。数据库始终以原始字节（`int64`）存储。

### 断线补记与日志标签

上传（TUN `rx_bytes` / `STATS_BYTES_IN`）和下载（TUN `tx_bytes` / `STATS_BYTES_OUT`）均从 VPN 用户的视角定义。在「连接日志」展开「详情」可按方向核对原始字节数：

```text
差值 = 断开上报 − 基线 − 采样累计
```

上下行独立计算：例如上传基线为 `20 MB`、采样累计 `75 MB`、断开上报 `100 MB`，差值为 `100 − 20 − 75 = 5 MB`，Agent 只把正差额 `max(0, 差值)` 计入断开时刻所在的 UTC 小时桶。负差值原样保留在连接日志中，不回扣已入账流量；基线未知时不推算补记量。

| 类别 | 界面显示 | 含义 |
| --- | --- | --- |
| 结束方式 | `正常断开` | 在线会话匹配到唯一断线 Hook 事件并完成结算 |
| 结束方式 | `未收到断开通知` | 连续 ≥3 次完整采样未见该连接且满 60 秒，按首次消失时刻先行结算 |
| 结束方式 | `延迟补录` | 按「未收到断开通知」结算后收到迟到的断线事件，补记正差额 |
| 结束方式 | `短时连接` | 连接在两次采样间隙内建立并断开，仅由断线事件入账 |
| 结束方式 | `匹配冲突` | 缺少连接时长或与同 PID/用户名的其他会话重叠，独立记录审计，不补记流量 |
| 状态标签 | `数据不完整` | 连接建于新数据库启用前或同秒首份快照前，无法确定零点基线 |
| 状态标签 | `计数重置` | 会话期间 TUN `ifindex`、设备名变化或内核计数回退 |
| 状态标签 | `差值异常` | 任一方向的负差值小于 `−max(4096 B, 采样累计 × 1%)` |

### 新数据库的计量起点

沿用原数据库重启或升级 Agent 不会改变计量起点。启用新数据库时，Agent 结合启用秒级时间戳与第一份完整在线快照划定基线：

- 连接建于启用前，或建于启用当秒且出现在首份完整快照中：以首次读到的 TUN 字节数为基线，只统计后续增量，日志标为「数据不完整」。
- 连接建于启用当秒，但在首份完整快照之后才出现：从零开始计量。
- 连接在启用当秒内建立并断开，只收到断线事件：标为「数据不完整」，不补记差额。

### 时区与查询范围

控制台默认按浏览器时区（`__Host-tz` Cookie）展示时间，无法获取时使用 `UTC`；历史链接可用 `tz` 参数锁定有效时区。所有查询均包含起始时刻、不含结束时刻：

- 「连接日志」按断开时间筛选，输入精确到分钟。
- 「流量分析」按 UTC 整点小时桶查询，输入非整点时向外扩展到完整 UTC 小时（例如在 `UTC+8` 查询 `09:15` 至 `10:20`，实际统计 `09:00` 至 `11:00`）；日、月按小时桶在当前时区的开始时刻归类。
- 「总览」今日与本月只累加当地零点及以后开始的 UTC 小时桶。以 `UTC+5:30` 为例，今日第一条记录从当地 `00:30` 开始；若在「流量分析」手动从 `00:00` 查询，向外取整后会包含前一日 `23:30` 开始的那一小时。

## 数据保留

| 数据项 | 保留规则 |
| --- | --- |
| 双端小时流量（`traffic_hourly`） | 永久保留，同步确认后仅推进 `acked_revision` |
| 中心在线快照 | 仅在内存中保留最新快照 |
| 中心实时速率（`rate_samples`） | 最近 10 分钟，每轮采样清理过期记录 |
| 中心连接日志（`session_audits`） | 自断线起保留 30 天，超期补传确认后直接丢弃 |
| 中心命令记录（`commands`） | 自创建起保留 90 天 |
| Agent 连接日志 | 对应 `revision` 获中心确认后删除；关联会话在无待传审计且不在断线队列后清理 |
| Agent 命令记录 | 已确认且满 24 小时后清理，未确认结果继续保留 |
| 断线队列文件（Spool） | 按 `event_id` 去重，事务提交成功后删除 `.json` 文件 |

断线队列中类型或权限错误、超过 `64 KiB` 或 JSON 无效的文件会被重命名为 `.json.bad` 留在原目录供人工检查；遇到临时 I/O 失败时保留原文件在下一轮重试。
