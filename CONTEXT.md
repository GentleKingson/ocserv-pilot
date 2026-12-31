# OcservPilot 术语

| 术语 | 含义 |
| --- | --- |
| 中心（Server） | 汇总节点上报的连接与流量数据，向管理员提供 Web 控制台。 |
| 节点与 Agent | 节点是在控制台登记的一台 `ocserv` 主机；Agent 是运行在该主机上的服务，负责采集、HTTPS 上报与命令执行，不监听入站端口。 |
| 同机部署 | 在同一台主机上同时运行 Server 与 Agent。两端使用独立账户、配置与数据库，可单独升级或卸载。 |
| 节点 ID 与节点 Token | 节点 ID 标识中心登记的节点；节点 Token 用于验证 Agent 身份。轮换 Token 不改变节点 ID，也不影响历史流量。 |
| 节点世代（数据库 ID） | 对应一份 Agent 本地数据库的唯一 UUID。沿用原库时 ID 不变；换用新库后需先在控制台[核对并确认新数据库 ID](docs/troubleshooting.md#数据库-id-待确认)。 |
| 心跳与连接快照 | 心跳表示 Agent 成功联系中心；连接快照是每 10 秒一次的在线用户与 TUN 字节采样。心跳正常时，单轮采样仍可能失败。 |
| 服务状态与封禁快照 | Agent 每 60 秒采集一次 `ocserv` 运行时长、认证失败计数与 IPv4 封禁列表（解封后即时补采封禁列表），满 90 秒未刷新标为未更新。 |
| 断线 Hook 与断线队列 | `ocserv` 在连接断开时调用 Hook 脚本，通过同目录原子重命名将事件写入 `/var/spool/ocservpilot/disconnect/`（Spool），由 Agent 入库并[核对流量](docs/reference.md#核对流量)。 |
| 运行时诊断（Doctor） | 本机 root 可重复执行的 20 秒只读检查（`ocpilot doctor server\|agent`），核验安装权限、数据库、sudo 授权、HTTPS 认证与 TUN 计数读取。 |
| 隔离验收 | 在一次性 systemd 容器与独立网络命名空间中，用真实隧道流量验证候选包的权限边界、日志静默、升级迁移与安装卸载流程。 |
