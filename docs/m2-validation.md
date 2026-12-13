# M2 采集与断线验收

以下字段来自上游源码，四个发行版的真实连接和容差均待验证。已执行的边界检查仅记录 M2 当时的结果。当前安装、M6 授权及 doctor 操作见[部署和验收](deploy.md)。

## 上游依据

核对 [ocserv 598ac1e878a5291ff9c3ddf0c71aa4aafdf731a6](https://gitlab.com/openconnect/ocserv/-/tree/598ac1e878a5291ff9c3ddf0c71aa4aafdf731a6) 的源码归档及其 [occtl 规格](https://gitlab.com/openconnect/ocserv/-/blob/598ac1e/doc/requirements/internal/occtl.md)（REQ-OCCTL-SEC-001、CLI-004/006/009、NET-002）。

- `src/main-ctl-unix.c:1210`、`src/common/system.c:106`：Linux 控制端校验对端 UID 0。`src/occtl/unix.c:1008,1530-1596,1650-1655`、`src/occtl/print.c:186-228`：`--json show users` 输出详情数组，`show status` 输出对象，`show ip bans` 输出数组。空字段可能省略。只转交用户白名单字段，丢弃会话标识等原始详情。
- `src/common/common.c:109-126`：列表含认证中的 worker。跳过 `pre-auth`、`authenticating`、`auth failed`。`connected` 必须有数字 ID（PID）、非空字符串 Username 和 Device、数字 raw_connected_at（最近连接 Unix 秒）。`raw_session_started_at` 是认证会话起点。`Remote IP`、`IPv4`、`IPv6` 是可选字符串，后两者对应客户端 VPN 地址（`src/main-ctl-unix.c:341-419`）。未知状态或在线身份缺失使整轮失败，只有有效快照参与消失判定。
- [官方 sample.config](https://gitlab.com/openconnect/ocserv/-/blob/598ac1e/doc/sample.config#L542-566) 和 `src/main-user.c:321,410-437,461`：直接 `execl` 脚本。ID 为 PID，环境值均为字符串；`REASON=disconnect` 时提供 USERNAME、DEVICE 和十进制 STATS_BYTES_IN/OUT。仅 `conn_time > 0` 时提供 STATS_DURATION，按 `time(NULL) - conn_time` 取整秒。缺失保留为 nil，不能当作 0 秒短连接。重连时新旧脚本无顺序保证，用户名和 VPN IP 可相同。
- `src/worker-vpn.c:555-556,2006-2079,2996-3042`：上传按解压后的 `plain_size` 计入 IN，下载 OUT 可能按压缩后尺寸。在线按用户视角读 rx_bytes 上传、tx_bytes 下载。单接口 `ReadErr` 时保留会话与旧基线。M3 仍需按世代、PID、用户名、时间和设备核对，按 event_id 去重，事务提交后才能删除文件。
- [sudoers(5)](https://man7.org/linux/man-pages/man5/sudoers.5.html) 及 Debian 12 本机 sudo 1.9.13p3 手册：`log_allowed`（1.8.29 起）控制允许命令的日志，`pam_session` 控制 PAM 会话。仅对 `OCP_COLLECT` 关闭两项。M2 不授权尚未实现的 execute。

## 已执行的边界检查

Debian 12 arm64 orb，Go 1.27.0、CGO 关闭。`TestSamples` 用构造输入和临时目录验证方向、接口消失和坏快照；`TestDisconnectSpool` 验证白名单、持续时间缺失与零值、文件模式。`visudo -cf deploy/sudoers/ocservpilot` 返回 `parsed OK`。

用编译产物在临时 chroot 以 root 调用 Hook，目录缺失时 2 秒限时内返回 0，目录就绪后生成单个 root 所有、继承测试目录组的 0640 JSON。普通用户直调特权入口被拒；root 输入附加字段、未知动作或超长值被拒。三个允许动作在本机均报 `fork/exec /usr/bin/occtl: no such file or directory`。未安装策略，未验证服务账户 sudo 授权。orb 缺 ocserv、occtl、`/dev/net/tun` 和服务账户，journal 无可核对记录，未发现 auth.log。

## 目标机验收步骤

Debian 12、Debian 13、Ubuntu 22.04、Ubuntu 24.04 各自执行并单独记录。当前四项均待验，无实测样本。仅在隔离测试节点操作。

1. 记录 `/etc/os-release`、`ocserv --version`、`occtl --version`、`sudo -V`，确认 `use-occtl`、默认控制套接字和同一网络命名空间。核对 `/usr/bin/occtl`、`/usr/local/bin/ocservpilot`、`/etc/ocservpilot/disconnect-hook` 和父目录由 root 控制，服务账户不可写。已有 disconnect-script 时人工串联并保留原脚本退出语义。Spool 为 `root:ocservpilot 0770`，父目录仅 root 可写。
2. `visudo -cf deploy/sudoers/ocservpilot` 通过后由管理员安装候选文件为 root:root 0440，执行 `visudo -c`、`sudo -l -U ocservpilot`。以实际服务账户执行 `printf 'users\n' | sudo -n /usr/local/bin/ocservpilot privileged collect`，另测 `status`、`bans`。检查额外 argv、未知 stdin、直接 sudo occtl 均被拒。勿扩大授权。
3. 由管理员记录测试起止时间，在服务账户下连续执行三次 users，再执行 `sudo -n /usr/bin/true` 和 `sudo -n -u ocservpilot /usr/bin/true`，两次都须返回 1。后台启动每次 sudo 并保存 `$!` 和退出码。按窗口和 sudo PID 核对 `journalctl -t sudo` 或 `/var/log/auth.log`，排除切换账户的外层日志。成功采集无 COMMAND 成功记录和 `pam_unix(sudo:session)` 开关记录，同账户对照须有 `command not allowed`、`USER=ocservpilot` 和 `COMMAND=/usr/bin/true`。无读取权限、无日志对照或查询失败均记未验证。
4. 真实连接下本机对照原始 `occtl --json show users`、服务账户读取的 ifindex 和 `statistics/{rx,tx}_bytes`、断线 JSON。逐项记录上述字段的类型、缺失、时间差和方向。分别跑压缩开关下单向上传、下载、短连接、重连，记录最后采样和最终计数、分方向有符号差及比例。仅归档脱敏白名单，用户名和 IP 一致替换，禁止保存原始会话标识。按样本校准异常标记，暂保留方案建议 `max(4096 字节, 已计值的 1%)`，不改入账公式。
5. 核对事件文件 `root:ocservpilot 0640`，在测试目录不可写时核对 Hook 返回 0 且错误脱敏。服务运行期间用 `stat` 核对双方数据库及存在的 `-wal`、`-shm` 属对应服务账户。无在线连接时连接字段、方向和压缩均记未验证。
