# 命令、路径与流量统计

[返回部署手册](deploy.md)

## CLI

用 `ocpilot --help` 查看命令。`server`、`agent` 和 `admin reset-password` 支持 `-config 路径`；`doctor` 检查默认安装路径。

[同机部署](deploy.md#同机部署)时，`update-alternatives` 自动模式优先选择 Server（20），其次是 Agent（10）。两端版本不同时可直接调用 `/usr/bin/ocpilot-server` 或 `/usr/bin/ocpilot-agent`，子命令不变。

| `ocpilot` 子命令 | 运行身份与用途 |
| --- | --- |
| `server`、`agent` | systemd 以各自服务账户启动 |
| `admin reset-password` | `ocservpilot-server` 交互初始化或重置管理员密码 |
| `doctor server`、`doctor agent` | root 检查本机安装和运行条件 |
| `hook disconnect` | ocserv 断线脚本调用，只写本地断线队列（Spool） |
| `privileged collect`、`privileged execute` | Agent 通过 `sudo -n` 采集或执行受限操作 |
| `privileged upgrade` | Agent 通过 `sudo -n` 启动固定的临时升级服务，不授权任意 systemd 命令 |

## 默认安装路径

| 路径 | 属主与组 | 权限 |
| --- | --- | --- |
| `/usr/bin/ocpilot-{server,agent}` | `root:root` | `0755` |
| `/etc/ocservpilot/server.json` | `root:ocservpilot-server` | `0640` |
| `/etc/ocservpilot/agent.json` | `root:ocservpilot` | `0640` |
| `/etc/ocservpilot/disconnect-hook` | `root:root` | `0755` |
| `/usr/share/ocservpilot-agent/upgrade-agent` | `root:root` | `0755` |
| `/var/lib/ocservpilot/server/` | `ocservpilot-server:ocservpilot-server` | `0700` |
| `/var/lib/ocservpilot/agent/` | `ocservpilot:ocservpilot` | `0700` |
| `/var/spool/ocservpilot/disconnect/` | `root:ocservpilot` | `0770` |
| `/etc/sudoers.d/ocservpilot` | `root:root` | `0440` |
| `/usr/lib/systemd/system/ocservpilot-{server,agent}.service` | `root:root` | `0644` |

## 默认周期与阈值

| 项目 | 周期或触发条件 |
| --- | --- |
| 处理断线队列 | 每 2 秒 |
| 采样、发送心跳、领取命令、汇总速率、刷新实时页面 | 每 10 秒 |
| 节点离线 | 距最后一次有效心跳满 30 秒 |
| 同步有变化的小时流量和连接日志 | 启动时处理完断线队列后立即同步，此后每 60 秒一次 |
| 查询服务状态和封禁列表 | 启动时及此后每 60 秒一次，执行含解封操作的一批命令后再查一次封禁列表 |
| 异常结算 | 连续至少 3 次有效采样未找到连接，且距首次发现连接消失已满 60 秒 |
| 命令过期 | 从中心创建起 60 秒，包含传输和排队时间 |
| 清理过期数据 | 每日一次 |

采样失败不算连接消失。断线记录写入数据库后，Agent 会在下一轮同步时上报。同步失败时，Agent 保留待传数据，按周期重试。若中心返回 `Retry-After`，Agent 会跳过指定等待期内的同步。

## 如何核对流量

### 读懂速率曲线

「总览」显示采样间隔内的平均速率。中心只汇总新收到的有效读数，在内存中保留最近 10 分钟的曲线，重启后重新开始记录。空心点表示只有部分数据，空白表示缺测，采集正常但无人在线时显示 0。核对累计用量请看「流量分析」。

控制台按十进制显示流量和速率：1 MB = 1,000,000 字节，1 GB = 1,000 MB，1 MB/s 表示每秒 1,000,000 字节。数据库仍以字节为单位保存流量。

### 核对断线时补记的流量

**上传和下载都从 VPN 用户的角度看。** 在「连接日志」展开「详情」，分别核对两个方向的字节数。基线是开始计量时已有的读数。

例如，上传基线为 20 MB，采样累计为 75 MB，断开上报为 100 MB。差值为 100 − 20 − 75 = 5 MB。Agent 只补记这 5 MB，计入断开时所在的小时。负差值保留在日志中，不扣减流量。基线无法确定时，不能用断开上报推算补记量。

### 新数据库从什么时候开始计量？

沿用原数据库重启 Agent 不会改变计量起点。启用新数据库时，Agent 根据第一份完整的在线连接快照确定基线：

- 连接在启用前或启用当秒建立，且出现在首份快照中：以当时的读数为基线，只统计之后的增量。
- 连接在启用当秒建立，但在首份快照之后才出现：从零开始计量。
- 连接在启用当秒内建立并断开，只收到断线通知：日志标记为「数据不完整」。

### 为什么同一时段的用量不同？

先核对页面标注的时区。控制台默认使用浏览器时区（`__Host-tz` Cookie），无法获取时使用 UTC。历史链接可用 `tz` 指定有效时区。查询包含起始时刻，不含结束时刻。

- 「连接日志」按断开时间筛选，输入精确到分钟。
- 「流量分析」按 UTC 整点保存的小时记录查询，范围向外取整。例如在香港查询 09:15 到 10:20，实际统计 09:00 到 11:00。日、月按小时记录的当地开始时间归类。
- 「总览」从当地零点起算，只包含零点及以后开始的小时记录。以 UTC+5:30 为例，今天第一条记录从当地 00:30 开始。手动查询从 00:00 开始则会包含前一天 23:30 开始的那一小时。

## 数据保留

| 数据 | 保留规则 |
| --- | --- |
| 双端小时流量 | 永久保留，同步确认后仅更新进度 |
| 中心在线状态 | 仅保留最新快照 |
| 中心连接日志 | 自断线起 30 天，过期补传经确认后丢弃 |
| 中心命令记录 | 90 天 |
| Agent 连接日志 | 对应版本获中心确认后清理 |
| Agent 命令记录 | 去重至少 24 小时，未确认结果继续保留 |
| Agent 待传统计、日志和结果 | 持续保留至中心确认 |
| 断线队列 | 按事件 ID 去重，事务提交后删除对应文件 |

Agent 给无效的断线文件加上 `.bad` 后缀，留在原目录供人工检查。读取、入库、删除或重命名失败时，Agent 会保留原文件，下一轮再试。
