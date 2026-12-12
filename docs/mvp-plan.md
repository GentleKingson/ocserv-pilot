# OcservPilot MVP 技术方案

状态为已确认的实施规格。目标用户是个人和小团队，管理少量自托管 ocserv 节点。优先简单部署、低资源消耗和低维护成本。流量用于运维统计，允许短时故障损失和单向校正带来的偏高，不承担财务结算。

## 1. 部署和技术选型

```text
浏览器 ── HTTPS ──┐
                 ├─ Caddy / Nginx ── 127.0.0.1:8080 ── Server ── SQLite
各节点 Agent ─────┘
  ├─ HTTPS 主动上报，响应携带命令，无入站端口
  ├─ 本地 SQLite 保存进度、累计值和待传数据
  ├─ sudo 固定入口调用 occtl，普通用户读取 TUN sysfs
  └─ 消费 Spool ← hook disconnect ← ocserv disconnect-script
```

中心单实例，每个节点一个 Agent。双方只通过 HTTPS 交换数据，不共享数据库文件。中心不可达时节点继续采集，恢复后分批补传。浏览器和 Agent 共用 HTTPS 端口，按路径和凭据隔离。

- 一个 Go Module、一个二进制，依赖标准库 `net/http`、`database/sql`、`os/exec`、`encoding/json`、`log/slog`。配置变更后重启生效，日志交 journald。
- 双端 SQLite 用 `modernc.org/sqlite`、原生 SQL 和内嵌有序迁移。管理员密码用 `golang.org/x/crypto/bcrypt`。
- `html/template` 服务端渲染，原生 JavaScript 和 Fetch 局部刷新。Chart.js 随静态资源通过 `go:embed` 内嵌，保留许可，无 CDN 和 Node.js 构建依赖。
- `CGO_ENABLED=0` 构建 Linux amd64、arm64 预编译包。首批支持 Debian 12/13、Ubuntu 22.04/24.04、systemd、原生安装的 ocserv。按能力探测与发行版验证结果声明兼容性。

### 源码布局与入口

```text
main.go         子命令分派，特权入口和 Hook 在加载普通配置前分流
server/         HTTP、认证、节点、接收、统计、审计、命令、数据库
  templates/    页面模板
  static/       JS、CSS、Chart.js
  migrations/   中心 SQL
agent/          调度、采样、对账、Spool、同步、命令、数据库
  migrations/   节点 SQL
ocserv/         occtl 解析、固定特权入口、断线 Hook
protocol/       两端实际共用的请求与响应类型
deploy/         install.sh、systemd/、sudoers/、config/
docs/           mvp-plan.md
```

按实现进度建立文件。CLI 为 `ocservpilot server`、`agent`、`hook disconnect`、`privileged collect`、`privileged execute`、`admin reset-password` 和 `doctor`，均使用同一可执行文件。

## 2. 产品范围

| 页面 | 必做行为 |
| --- | --- |
| 总览 | 在线节点、去重用户名数、连接数、上下行速率、今日及本月流量、最近 24 小时趋势 |
| 节点管理 | 注册、状态、版本、最后心跳、时钟偏差、Token 轮换与吊销、世代变更确认 |
| 在线连接 | 节点、用户名、来源 IP、VPN IP、连接时长、累计字节、速率、按连接或用户踢出 |
| 流量统计 | 按节点、用户、时间范围查询，小时、日、月聚合及排行榜 |
| 会话审计 | 最近 30 天已结束会话、起止时间、连接信息、累计值、最终值、差额、异常原因 |
| 运维管理 | IP 封禁列表、解除封禁、重载配置、命令状态和结果记录 |

节点独立记账，同名用户按原始用户名精确匹配聚合，可下钻到节点。中心内存仅保留每节点最新在线、服务和封禁快照。重启后等待新快照，过期数据标为陈旧，离线节点不参与实时合计。历史统计只读小时桶，不叠加在线快照或审计。

**明确排除** VPN 账号、密码和认证后端管理，在线编辑配置、证书管理、服务启停，限速、配额、自动断开及商业计费。排除主机监控、外部通知、Webhook、多管理员、RBAC、SSO、OAuth、集群和高可用。排除微服务拆分、Redis、消息队列、重型时序库、WebSocket、SSE、独立控制通道、Agent 自动升级、远程 Shell、任意命令、自定义报表和长期原始采样。节点时钟偏差只在 UI 和 doctor 提示。

## 3. 调度与在线采集

| 工作 | 默认周期或阈值 |
| --- | --- |
| 消费断线 Spool | 2 秒 |
| 在线采样、心跳携带快照并获取命令、Web 实时刷新 | 各 10 秒 |
| 上报变更小时桶和审计、查询服务状态和封禁列表 | 各 60 秒 |
| 中心判离线 | 距最后一次有效心跳 30 秒 |
| 异常结算 | 连续 3 次成功采样缺失且自首次发现消失已满 60 秒 |
| 命令有效期 | 自中心创建起 60 秒 |
| 清理 | 每日一次 |

同类采集不重叠。每轮通过固定入口执行一次 `occtl --json show users`。低频查询用 `occtl --json show status` 和 `occtl --json show ip bans`。Agent 在同一网络命名空间按 Device 读取 `/sys/class/net/<Device>/statistics/`，校验单个接口名，禁止路径穿越。无需逐连接启动 sudo 或依赖 occtl 的 libnl 流量字段。

| 用户视角 | 在线来源 | 断线来源 |
| --- | --- | --- |
| 上传 | rx_bytes | STATS_BYTES_IN |
| 下载 | tx_bytes | STATS_BYTES_OUT |

上游参考提交 `598ac1e`。JSON 列表进入详情输出，见 `src/occtl/unix.c:1008-1009`、`src/occtl/unix.c:1568-1574`、`src/occtl/unix.c:1650-1655`。脚本 ID 是进程 PID，见 `src/main-user.c:321`、`src/main-ctl-unix.c:342`。脚本设置 USERNAME、DEVICE、STATS_BYTES_IN、STATS_BYTES_OUT 和有连接时间时的 STATS_DURATION，见 `src/main-user.c:410-437`。上游收包按解压后长度、发包可能按压缩后长度累计，见 `src/worker-vpn.c:2006-2079`、`src/worker-vpn.c:3004-3042`。两端计数可能自然偏离。

### 会话识别和生命周期

1. 在节点世代内以 PID、用户名、连接开始时间识别连接，首次识别生成稳定的内部 session_id。优先读取 raw_connected_at，区分最近连接与原始认证会话。Device 和接口 ifindex 辅助识别复用。PID、用户名或设备名均不可单独充当会话键。
2. Hook 保存事件发生时间、唯一 event_id、ID、USERNAME、DEVICE、持续时间和最终字节等白名单字段。匹配时结合发生时间减 STATS_DURATION 推算开始时间，允许秒级舍入与调度延迟，结合设备核对。先查已有结算记录。可靠识别为未采样短连接时直接按最终值入账。候选冲突时保留异常审计，禁止猜测合并或重复全额入账。
3. Agent 启动先恢复 SQLite 状态并消费积压事件，再采集。按顺序处理采样与结算，过时快照不得复活已结算连接。查询失败、JSON 无效或必要字段缺失时跳过该轮并报告，禁止当成空列表。单接口读取失败保留该会话上次基线，其他会话照常处理。
4. 连续 3 次有效列表缺失才进入待结算，重新出现则取消等待。满 60 秒仍无断线事件时用已计值异常结算。保留可匹配的异常结算状态直到迟到事件完成校正。失败轮次不推进消失判断。
5. Agent 数据库全新初始化或换代时，已在线且可能跨世代的连接以首次观测建立起点，记录基线，在结算时同口径扣除起点。避免将旧世代已记流量再次全额入账。首次接入前或丢库期间无法恢复的部分标记为不完整。

### 增量和校正

上下行独立用 int64 字节，采样速率取相邻有效样本的增量除以实际单调时间间隔。重启后首个速率样本显示待采集。

- 正常新连接首次计入已经产生的字节，后续计入 `max(0, 当前计数 − 上次计数)`。接口复用或回退时核对身份，重新建立基线并标异常，禁止无符号下溢。
- 每次采样在同一事务内更新基线、会话累计、对应小时桶和 revision。增量归采样小时，不按跨小时停留时长分摊。
- 断线时计算 `差额 = 同口径最终值 − 已计值`，仅补 `max(0, 差额)` 到事件发生小时。迟到事件使用原发生时间。异常结算后只补一次，更新原审计。事务提交后才能删除 Spool 文件。
- 负差额始终保留审计值，永不扣账。初始建议按方向使用 `max(4096 字节, 已计值的 1%)` 作为标记容差，超出才标记计数差异。压缩可导致较大系统性差异，已确认的压缩差异单独注明。M2 用真实样本校准阈值，容差不参与流量计算。
- 不保存逐样本流水或逐会话小时贡献。正常短连接由 Hook 覆盖，Hook 落盘失败且无采样的连接可能丢失。异常断线可能损失最后采样后的流量，单向校正可能偏高。

## 4. 持久化和同步

### SQLite 约束

双方各自使用本地文件，统一经 modernc.org/sqlite DSN 为每条物理连接应用设置。建议默认等待锁 5 秒。

```text
file:/var/lib/ocservpilot/agent/agent.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)
```

中心替换为 server/server.db。WAL 是数据库持久模式，其余设置需要逐连接生效。写句柄在首次使用前设置 `SetMaxOpenConns(1)`，默认共用此句柄。事务内只通过 tx 查询和更新，及时关闭 Rows，不持锁做网络或进程调用。外部锁仍可能导致 SQLITE_BUSY，失败要回滚并保留待处理状态。迁移失败停止启动。

| 中心表 | 数据和约束 |
| --- | --- |
| admins、web_sessions | 单管理员及 bcrypt 哈希、登录会话与有效期 |
| nodes | 节点身份、token_hash、授权状态、最后心跳、版本和时钟偏差 |
| node_epochs | 节点和 epoch_id 唯一，记录待确认、当前或已退休 |
| traffic_hourly | 唯一键 (node_id, epoch_id, username, hour_start)，上下行累计、revision |
| session_audits | 按节点、世代和 session_id 唯一，记录审计版本与结算详情 |
| commands | UUID、节点、世代、动作、目标快照、创建与到期时间、状态及结果 |

| Agent 表 | 数据和约束 |
| --- | --- |
| meta | 本库固定 epoch_id 及迁移元数据 |
| sessions | 身份、基线、累计、消失时间、结算状态、event_id 去重信息 |
| traffic_hourly | 本世代 (username, hour_start) 唯一，上下行累计、revision、acked_revision |
| session_audits | 待传会话记录和版本，独立于统计 |
| commands | UUID 唯一，执行标记、结果及回传确认状态 |

普通本地主键用 SQLite INTEGER PRIMARY KEY。协议中跨端身份使用稳定标识。时间存 UTC Unix 秒，hour_start 表示小时边界的绝对时间。中心统一指定统计时区，默认 UTC，按同一时区确定桶边界及日、月范围，查询使用左闭右开区间。最近 24 小时按连续小时展示，区分无数据与零流量。

### 协议和确认

- 中心创建节点并发放独立 Token。Agent 首次初始化数据库生成随机 UUID 作为 epoch_id，注册绑定首个世代，普通重启不变。新世代需管理员确认，旧世代退休、历史保留、旧命令失效。同世代备份回滚若版本落后则提示人工处理，不擅自重置版本。
- 心跳认证后校验 node_id、epoch_id，携带节点时间、版本、采集状态和最新快照。响应携带中心时间与仍有效的命令。命令结果随心跳回传，中心幂等确认。历史同步独立分批进行，不阻塞心跳。
- 小时桶上传累计值，每次变更递增 revision。中心只接受当前世代更高版本且两方向累计均不回退的数据。相同版本相同内容幂等确认，旧版本忽略，版本冲突或累计回退报错。新世代另起桶，查询跨世代求和。
- 中心事务提交后按键和版本确认，Agent 只推进已确认版本。发送期间再次更新的行继续待传。会话审计按稳定会话键和版本更新，迟到校正覆盖旧审计。审计重传不触发统计计算。
- 失败保留待传状态，下次按有限批次继续。快照只覆盖最新状态，不补传过时在线列表。

### 保留策略

| 数据 | 清理规则 |
| --- | --- |
| 双端 traffic_hourly | 永久保留，确认后仅更新同步进度，迟到补记沿用原桶及版本 |
| 中心 session_audits | 按断线时间保留 30 天，已过期补传确认后丢弃 |
| 中心 commands | 90 天 |
| 中心在线状态 | 最新快照 |
| Agent session_audits | 收到对应版本确认后清理 |
| Agent commands | 去重至少 24 小时，未确认结果保留至确认 |
| Agent 未确认统计、审计、结果 | 确认前保留 |
| Spool | 成功入库后删除，已提交但删除失败时凭 event_id 去重 |

清理审计不得删除仍需迟到校正的会话基线。已完成结算的临时去重信息在关联文件已删除且无待处理事件后清理。永久桶只保存聚合值，容量随活跃用户小时数增长。

## 5. 认证与运维安全

### 中心认证

- 首次安装完成迁移后，以中心服务账户在本机交互运行 `ocservpilot admin reset-password`，无账号则创建唯一管理员，已有则重置并撤销登录会话。终端隐藏输入并二次确认，禁用默认密码、命令行明文密码及未初始化时的 Web 注册。
- bcrypt 存密码。安全随机 Session 设置 HttpOnly、Secure、SameSite，服务端校验有效期，退出即撤销。浏览器写操作校验 CSRF Token。
- 每节点由 crypto/rand 生成 32 个随机字节，编码为 base64url Token。中心 nodes 只存所发 Token 字符串的 SHA-256 哈希，恒定时间比较。仅创建、轮换成功时一次展示，响应禁止缓存，轮换或吊销立即使旧值失效。
- Agent 将明文放在权限受限的 agent.json，经验证服务端证书的 HTTPS Authorization Bearer 头发送。Token 不进 URL、日志、审计和错误回显。节点身份仅可操作自己的上报与结果接口，不能代替管理员发命令。

### sudo 与日志

上游在 Linux 校验控制连接的 UID，见 `src/main-ctl-unix.c:1210` 和 `src/common/system.c:106`。Agent 用普通用户 ocservpilot，特权只覆盖固定 occtl 操作。安装时锁定 root 所有的程序、父目录、sudoers 和 occtl 绝对路径，Agent 无写权限。

建议 sudoers 模板如下，实际部署需通过目标机语法检查和日志验证。

```sudoers
Cmnd_Alias OCP_COLLECT = /usr/local/bin/ocservpilot privileged collect
Cmnd_Alias OCP_EXECUTE = /usr/local/bin/ocservpilot privileged execute
Defaults!OCP_COLLECT !log_allowed, !pam_session
ocservpilot ALL=(root) NOPASSWD: OCP_COLLECT, OCP_EXECUTE
```

- 按命令别名限制成功日志和 PAM 会话。禁止账户级 `Defaults:ocservpilot !syslog, !pam_session`，以免影响运维与拒绝日志。保留系统拒绝日志，采集程序失败由应用记录。正常心跳和采集不逐次写日志，相同连续错误按窗口汇总。
- Agent 使用 sudo -n，动态数据走有长度限制的标准输入。特权入口自行校验固定动作、正整数 PID、规范 IP 和目标身份，拒绝未知字段和附加参数。不读取 Agent 可写配置或可控程序路径。固定环境、绝对路径、参数数组和超时，禁止 Shell、sudoers 通配符或直接授权任意 occtl。
- collect 仅允许三项只读查询。execute 仅允许身份复核所需查询、`occtl disconnect id`、`occtl unban ip`、`occtl reload`。按用户名操作展开为连接集合。重载由 occtl 触发，见 `src/main-ctl-unix.c:281`。运行时禁止调用 systemctl、直接发信号或管理 VPN 服务生命周期。
- doctor 由有日志读取权限的本机管理员发起，以实际服务用户连续执行数次只读采集，按测试窗口和调用进程核对 journal 或 auth.log，检查成功日志及 `pam_unix(sudo:session)` 开关会话记录。无法读日志时报告未验证，不为 Agent 增加读全系统日志的权限。

### 断线 Hook

ocserv 直接执行脚本路径，见 `src/main-user.c:461`。安装 root 所有且 Agent 不可写的固定包装脚本，通过绝对路径 exec 二进制的 hook disconnect 子命令。已有 Hook 必须提示手动串联，保留原脚本语义。

Hook 仅提取白名单环境变量，在本地 Spool 内以唯一名写临时文件，关闭后同目录原子重命名。Agent 只读已完成的普通事件文件。目录建议 root:ocservpilot 0770，文件 root:ocservpilot 0640，拒绝符号链接，临时文件排他创建。Hook 不访问网络、SQLite 或 sudo，不等待 Agent，不重试。所有可处理路径快速返回 0，解析或写入失败只记脱敏错误。Agent 入库失败保留事件，单个坏文件不阻塞其余消费。

### 命令时效、时钟与防重放

1. 中心持久化 UUID、node_id、epoch_id、动作、目标快照和截止时间，创建后 60 秒到期。每次下发前再次判定，向下取整剩余秒数为 ttl_seconds，剩余不足一秒不下发。响应禁止缓存。
2. Agent 在发送心跳前记录含单调读数的 Go time.Now()。以该时间加 ttl_seconds 为本次保守截止点，完整扣除请求往返和本地排队时间。拒绝越界 TTL 或已超时响应，复核后紧邻执行再次检查，子进程超时受剩余预算约束。单调时间不序列化，不跨重启恢复旧响应。
3. 心跳返回中心响应时间。Agent 用请求前后本地墙钟中点估算偏差，结合单调往返时长评估误差，下次心跳回报。建议偏差绝对值扣除半个往返时长后超过 30 秒时在节点页和 doctor 告警。时钟偏差影响分桶诊断，命令授权只依据中心有效期和本地单调预算。
4. 先验证世代及命令身份。Agent 在执行副作用前以唯一 UUID 事务提交执行标记。重复投递只返回已知状态。重启发现执行中记录时标记结果未知，不自动重试。中心只在未过期且未获确认时重投同一 UUID，不生成替代命令。
5. 踢人前重新查询，逐条核对 PID、用户名、连接开始时间，目标已变化则拒绝。按用户名踢出仅覆盖发起时已选的会话，新连接不在集合内。上游 `src/main-ctl-unix.c:866` 按 PID 执行，查询与断开之间仍有短暂竞态。
6. 结果区分成功、失败、拒绝、过期、结果未知，保存逐目标原因。已下发但未确认执行结果时不得直接认定未执行。未知结果需管理员重新检查后决定是否另发命令。

## 6. 安装和诊断

| 路径 | 用途 |
| --- | --- |
| /usr/local/bin/ocservpilot | root 管理的单二进制 |
| /etc/ocservpilot/server.json、agent.json | 按角色生成配置，root 所有、对应服务组只读 |
| /etc/ocservpilot/disconnect-hook | root 所有的断线入口 |
| /var/lib/ocservpilot/server/server.db、/var/lib/ocservpilot/agent/agent.db | 对应服务用户维护，含各自 WAL 和 SHM 文件 |
| /var/spool/ocservpilot/disconnect/ | Hook 与 Agent 交换断线事件 |
| /etc/systemd/system/ocservpilot-server.service、ocservpilot-agent.service | 按角色安装 |
| /etc/sudoers.d/ocservpilot | Agent 固定权限 |

Shell 脚本按 server 或 agent 安装预编译包、用户、目录、模板和 unit。服务分账户，中心账户不授予 sudo。若同机部署，数据库目录按角色隔离，避免互写。Agent 的 systemd 限制不得阻断固定 sudo 提权路径。操作步骤见[部署和验收](deploy.md)。

- 中心先初始化管理员，接入反向代理和 TLS，然后注册节点。
- 节点配置中心地址、节点身份与 Token。检查 ocserv 控制接口、原生脚本和环境。先用 `visudo -cf` 校验候选文件，安装后检查完整 sudoers。检测到已有 disconnect-script 时停止自动接管并提供串联说明。
- doctor 检查配置权限、程序所有权、固定权限、日志静默、JSON 字段、sysfs 可读性、Spool 权限、数据库目录、HTTPS 及时间偏差。无在线连接时报告尚未验证的连接字段，禁止伪报成功。
- 升级保留配置、数据库与世代。卸载默认保留数据，显式清除才删除。处理 Hook 引用，避免留下失效的脚本路径。服务安装管理和运行时 VPN 运维权限分开。

## 7. 实施顺序与验收

| 阶段 | 可验收结果 |
| --- | --- |
| M1 | Go 工程、CLI、JSON 与内嵌迁移可启动，重开数据库后核对四项 PRAGMA |
| M2 | 目标发行版实测字段、TUN、Hook、权限和日志，形成脱敏样本及兼容记录 |
| M3 | 在线、短连接、异常结算、迟到补记、重启及 Spool 去重闭环 |
| M4 | 注册、Token 轮换、心跳、时钟提示、断网补传、乱序防回退与世代切换 |
| M5 | 管理员初始化和认证、总览、节点、连接、统计、审计可用 |
| M6 | 运维页及命令闭环，过期、重放、目标变化、执行中崩溃均按规则处理 |
| M7 | 安装、升级、卸载、doctor、部署文档及六个页面联验 |

**M2 实测要求** 在每个目标发行版记录 ocserv 和 sudo 版本，用真实连接对照 `occtl --json show users` 和 disconnect-script。核实 ID、Username、Device、开始时间、IP 字段、类型、缺失情况及 STATS_DURATION 的精度。分别做单向上传、下载、压缩开关、短连接和重连，记录 TUN 与最终计数差，校准容差。验证只读采集无 PAM 刷屏、普通用户不能扩大参数、Hook 写失败快速返回 0，数据库及其伴随文件均属服务账户。上游源码仅作为核对起点。

**核心行为样本**

- 上一小时累计 100 MB、本小时新增 2 MB、最终 99 MB，保留 100 和 2，审计记录 −3 MB。另测断线最终值更大的情况，重复消费仅补一次。
- 一条跨日连接在中心离线时异常结算，超过 7 天收到迟到事件，原小时桶接续累计和 revision。乱序重传、丢失确认、重启不重复计入。日、月和 24 小时视图一致。
- 模拟节点墙钟偏移、响应迟到、PID 复用和同一命令重复下发，过期或错目标不执行，执行结果未知不自动补执行。轮换后旧 Token 无效，日志和中心库无明文。

参考 [sudoers 手册](https://man7.org/linux/man-pages/man5/sudoers.5.html)、[modernc.org/sqlite 驱动文档](https://pkg.go.dev/modernc.org/sqlite) 和 [ocserv 上游源码](https://gitlab.com/openconnect/ocserv/-/tree/598ac1e)。
