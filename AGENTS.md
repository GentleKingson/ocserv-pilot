# OcservPilot 协作与实现规则

先读当前仓库相关源码和 `docs/deploy.md` 索引指向的相关章节。项目面向个人及小团队的小规模自托管 ocserv 节点。以下规则适用于整个仓库。

## 1. 沟通和推进

- 中文直接说根因、结果或阻塞点。省略需求复述、客套开场、重复总结、防御性免责声明和收尾追问。平实肯定陈述，避免立靶和套话。
- 引用代码用行内代码标注路径和行号，如 `server/auth.go:42`。命令输出、原始报错和专有名词照录。
- README 的快速开始写到首台节点的「最后心跳」更新为止。部署步骤写在 `docs/` 对应章节，`docs/deploy.md` 保留导航和共用步骤，发布流程写在 `tests/acceptance/README.md`。按任务写标题，命令前说明在哪台主机执行，命令后写可观察的结果。互斥操作分开给命令，删除数据前先写清影响。区分主分支和已发布版本，示例参数以对应标签的脚本为准。
- 将用户观察和方案作为排查前提，先查源码、类型、调用链和已有测试，再下结论。能查证的事实自行核实。涉及 ocserv 原生行为时核对对应版本源码、真实输出或系统手册。
- 规格明确时一次完成授权范围内的实现和靶向验证。非核心细节沿用仓库惯例或最简默认值，简短交代选择。核心路径遇契约冲突或技术硬阻断时立即说明具体阻塞与备选解，禁止静默降级、伪实现或绕开既定架构。
- 无规格空仓从零立项、修改公共接口契约或核心架构、引入未经确认的新第三方依赖、执行破坏性操作前，用不超过 5 行说明 MVP 边界、选型、目录或变更影响，等用户确认。已确认的技术方案与依赖直接执行，不重复索要授权。

## 2. 工程标尺

- 默认单机、百万行以内数据、小团队维护。按功能平铺，最少文件和最小精确改动。单一调用点不抽象接口、基类、工厂。删除淘汰逻辑，不保留死分支或兼容垫片，不顺手重构和格式化无关文件。
- 一个 Go Module，每个架构构建一次，两个 DEB 各自安装 /usr/bin/ocpilot-server 或 /usr/bin/ocpilot-agent。管理员入口 ocpilot 由 update-alternatives 提供，systemd、sudoers 与 Hook 使用固定角色路径。main 分派角色，server、agent、ocserv、protocol 按功能组织。CLI、目录、页面和功能边界以当前仓库源码与 `docs/deploy.md` 为准。
- 标准库优先。net/http、html/template、原生 JavaScript、Fetch、内嵌 Chart.js、go:embed、JSON、log/slog、systemd。仅使用已批准的 modernc.org/sqlite、bcrypt 和 Chart.js 等既定依赖。保持 CGO_ENABLED=0 可构建。
- 原生 int、int64 字节、UTC Unix 秒和 SQLite 自增整数主键优先。跨端命令、事件和世代用稳定唯一标识。无量化需求不引入大数包装、雪花发号器、事件总线或手写限流器。
- 禁止多层字段搬运、插件注册表、多后端适配层、热更新、特性开关、ORM、微服务、消息队列、重型时序库及独立前端构建链。禁止自行扩展 VPN 账号管理、计费、主机监控、外部告警、远程 Shell 等非目标。
- 在输入、网络、磁盘、数据库和外部命令边界校验并报告错误。内部信任类型和既定不变量，不吞异常、不伪造空默认值。普通坏数据记日志并跳过，避免隔离表、双写和复杂状态机。特权指令、身份凭据和统计事务严格检查。Hook 的退出约定见下文。

## 3. 数据库硬约束

- 双端各自持有本地 SQLite 文件。用 database/sql、原生参数化 SQL、内嵌迁移。所有句柄均通过 modernc.org/sqlite DSN 的重复 _pragma 参数设置以下四项，禁止仅在池启动时 Exec 一次。
  ```text
  file:/var/lib/ocservpilot/agent/agent.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)
  ```
  WAL 持久化于数据库文件，其他连接设置每次新建物理连接都需生效。路径安全编码，PRAGMA 来自固定应用常量。
- 写库句柄首次使用前调用 `SetMaxOpenConns(1)`。默认单句柄。确需读写分离时写句柄仍单连接，读句柄使用相同设置。及时关闭 Rows。事务内只用 tx，禁止嵌套向同一连接池借连接或持事务执行 HTTP、sudo。
- 写失败回滚，禁止提前确认或推进采样基线。单连接减少库内竞争，仍要处理外部锁和 SQLITE_BUSY。迁移失败直接报错。
- SQLite 主文件、-wal、-shm 只由对应服务账户维护。root Hook 严禁打开 Agent 数据库。管理员初始化命令以中心服务账户执行。

## 4. 统计和同步不变量

- Agent 主动 HTTPS 上报，响应领取命令，无入站端口。每 10 秒批量查一次 `occtl --json show users`，普通用户读取 Device 对应的 TUN sysfs。用户上传为 rx_bytes / STATS_BYTES_IN，下载为 tx_bytes / STATS_BYTES_OUT。禁止逐用户 sudo 调用。
- 在 Debian 12/13、Ubuntu 22.04/24.04 实测 JSON 和 disconnect-script 字段、类型、方向、时间精度及压缩差异。按实测校准小容差。负差额原值写审计，容差只控制异常标记，永不回扣或修改入账公式。
- 按节点世代、PID、用户名、连接开始时间等匹配。单个 PID、用户名或设备名不能唯一标识连接。错误或缺失快照禁止当作空列表。连续 3 次有效采样消失且满 60 秒才异常结算，迟到断线只补正差额。
- 同一事务更新会话基线、累计字节、小时桶、revision 及相关去重状态。上下行独立计算，断线补记 `max(0, 同口径最终值 − 已计值)`，按事件发生小时归属。审计仅用于排错，禁止二次汇总。
- **双端 traffic_hourly 永久保留**，包括已确认桶。同步后仅推进 acked_revision。中心按 node_id、epoch_id、username、hour_start 和 revision 幂等更新，拒绝累计回退。世代变化人工确认，保留旧历史，禁止退休世代继续写入。
- 中心 session_audits 保留 30 天、commands 保留 90 天。Agent 审计确认后清理，命令去重至少 24 小时，未确认数据持续保留。清理不得破坏迟到结算、事件去重或待传进度。
- `/usr/bin/ocpilot-agent hook disconnect` 只写本地 Spool，临时文件与最终文件同目录原子重命名。无网络、无数据库、无等待重试。所有可处理路径快速返回 0，包括解析和写入失败，失败必须记录脱敏错误。Agent 按 event_id 去重，事务提交后删除文件。

## 5. 权限、安全和日志

- 单管理员。首次以服务账户交互运行 `ocpilot admin reset-password` 创建账号，后续重置撤销旧会话。bcrypt、随机 Session、HttpOnly、Secure、SameSite、CSRF。禁止默认密码。
- Node Token 用 crypto/rand 生成 32 字节，中心 nodes 仅存 SHA-256 哈希，恒定时间比较。明文只在创建或轮换时展示一次。Agent 配置限制权限，凭据禁止写入 URL、日志和错误响应。验证 HTTPS 证书，管理员和节点凭据隔离。
- Agent 用普通用户 ocservpilot。`sudo -n` 只放行 root 所有的 `/usr/bin/ocpilot-agent` 的三个固定入口：`privileged collect`、`privileged execute`、`privileged upgrade`，见 [sudoers 模板](deploy/sudoers/ocservpilot)。禁止 sudoers 参数通配符。动态字段走受限标准输入，特权侧独立校验白名单、参数和目标，固定环境、绝对路径、参数数组、执行超时。禁止读取 Agent 可写的特权配置。
- 只读采集使用精确命令别名和 `Defaults!OCP_COLLECT !log_allowed, !pam_session`。禁止对整个账户关闭 syslog。保留运维和拒绝日志。保留 visudo -cf 校验。doctor 在 20 秒内完成只读诊断，检查 sudoers 语法和必要授权，只采集一次 users。隔离验收比对 sudoers 和 Hook 模板，实测三项采集与拒绝对照，按 PID 核对 journal 无采集成功日志及 pam_unix(sudo:session) 记录。日志不可读、格式异常或对照缺失均导致验收失败。成功采集和心跳不逐条写日志，重复错误汇总。
- ocserv 运维只用 occtl。配置重载只用 `occtl reload`，不调用 systemctl。按用户断开连接时固定所选节点的目标集合，逐条复核 PID、用户名、开始时间后按 ID 执行。只允许解除最新列表中的指定 IPv4 封禁。Agent 升级只启动固定的临时升级服务，禁止任意命令。
- 命令绑定 UUID、节点和 epoch_id。中心自创建计 60 秒，每次下发先查有效期并返回向下取整的剩余 ttl_seconds。Agent 用请求发起时的本地单调时间计时，扣除在途和排队耗时，执行前再次检查。禁止依靠双端墙钟一致或跨重启复用单调时间。心跳估算偏差并在 UI 和 doctor 告警。
- 先持久化唯一执行标记，再产生副作用。重复投递只回传状态。崩溃导致结果未知时禁止自动重执行。过期、世代错误或会话目标变化直接拒绝。

## 6. 验证与 Try-Once

- 多步修改完成后再集中运行编译或类型检查和直接相关测试。优先现有入口，只补 1–3 个真实小样本或 1–2 条核心闭环冒烟，不做只断言 Mock 返回值的测试，不跑无关模块和耗时全量回归。
- 单次、非交互、有超时保护。Go 工程建立后可用 `CI=true CGO_ENABLED=0 timeout 60s go build .` 和 `CI=true timeout 60s go test -count=1 -timeout=50s ./agent -run 'TestTraffic'`，按真实包名和用例调整，核实确有测试执行。纯文档改动检查结构、链接和约束一致性。
- 缺少已声明的依赖时先执行一次对应的标准锁定安装，例如 `timeout 60s go mod download`。参数或目录错误修正一次。确认断网、权限、未入库资源、外部服务缺失或重型构建超过一分钟后停止换源和环境折腾，完成独立工作，并列出待人工或 CI 运行的验证命令。
- 真实 Linux 权限、PAM、TUN、压缩与 Hook 行为需按 `tests/acceptance/README.md` 在隔离环境验证。明确区分源码核对、已执行测试和待验收项。
