[部署手册](deploy.md) / 诊断与排错

# 诊断与排错

## RPM 配置检查

在 EL 主机将 `pkg` 设为实际角色（中心 `ocservpilot-server`，节点 `ocservpilot-agent`），检查已安装版本和配置完成标记：

```sh
pkg=ocservpilot-agent
rpm -q --qf '%{VERSION}-%{RELEASE}\n' "$pkg"
sudo cat "/usr/share/$pkg/configured"
```

两行应完全相同。若标记缺失或不一致，即使 RPM 数据库已登记新版，也要检查 DNF 或升级日志中的脚本报错，先修复账户、授权或目录权限。按[手动升级](upgrade.md)停服备份后，用 `sudo dnf reinstall ./已校验的同版本文件.rpm` 重新配置，再核对标记、启动并运行诊断。不要手写标记或覆盖数据库。

若反向代理访问回环地址失败，或断线后没有统计记录，请在对应主机检查 `getenforce`、`sudo ausearch -m AVC -ts recent`（需要 audit 工具）及相关路径的 `ls -Z`。先确认实际拒绝的进程、目标和文件标签，再按本机策略修复。不要关闭 SELinux 或直接放开整个服务账户。

## 运行本机诊断

在出现异常的中心主机或节点主机以 `root` 运行只读诊断：

| 执行位置与命令 | 检查范围 |
| --- | --- |
| 中心主机：`sudo ocpilot doctor server` | 二进制、配置与 systemd 单元路径及各级父目录 root 控制权限；`ocservpilot-server` 读取配置与只读打开 WAL 库；管理员密码是否已设置 |
| 节点主机：`sudo ocpilot doctor agent` | 上述基础路径与数据库检查；`occtl` 路径、`visudo -c` 及三项 `privileged` 免密授权；断线队列读写权限；发送空历史批次核对 TLS、Token、数据库 ID 与时钟偏差；采集一次在线用户并验证 TUN `sysfs` 读取 |

诊断总时限为 20 秒。输出仅含 `[通过]`、`[告警]` 或 `[跳过]` 时退出码为 `0`；出现 `[失败]` 或超时则退出码为 `1`。`doctor agent` 不会注册新世代、刷新心跳或领取命令，可随时重复执行。

[空机接入](install.md#新主机先接入-agent)后，诊断仍检查权限、队列和中心认证。确认未安装时跳过 `occtl` 和 TUN；已安装但尚未启动时仍核对 `occtl` 路径，跳过在线采样和 TUN。包与服务状态不一致时，请先检查包管理器和 `systemctl status ocserv.service`。已进入常规监控的节点不跳过这些检查。

服务启动失败时，在对应主机查看最近 50 行日志。

在中心主机查看 Server 日志：

```sh
sudo journalctl -u ocservpilot-server -n 50 --no-pager
```

在节点主机查看 Agent 日志：

```sh
sudo journalctl -u ocservpilot-agent -n 50 --no-pager
```

## 常见故障排查

### 核对 ocserv 首装结果

若节点详情没有「安装 ocserv」，先核对首次接入时是否选择[允许首次安装](install.md#从控制台首装-ocserv)、心跳是否在线、有无待确认的数据库 ID 或未结束的升级任务。Agent 只在确认服务账户有 `privileged install-ocserv` 授权后开放入口。`doctor agent` 会检查许可与额外 sudoers 是否一致；若重装后仍有 `ready` 或 `failed` 记录但授权已移除，请按[手动接入](node.md)配置 ocserv，不要手改许可或补写 sudoers。

「已下发」表示中心已发出命令，「安装中」表示 Agent 已确认临时服务在运行。轮换或吊销 Token 会停止投递，已启动的安装仍会继续。若 15 分钟后显示「状态未知」，请勿重复提交。网络恢复后 Agent 按原命令 ID 补报，中心核对同一节点、数据库 ID、平台、架构和包版本后才确认成功。

在节点主机查看任务回执和临时服务日志，将 `id` 与「运维 → 操作记录」中的完整命令 ID 比对：

```sh
sudo cat /etc/ocservpilot/ocserv-install.json
sudo journalctl -u ocservpilot-ocserv-install -n 30 --no-pager
```

| `state` | 处理方式 |
| --- | --- |
| `ready` | 尚未开始。若提示安装目录已锁定，先等升级或卸载结束，再核对授权和节点身份 |
| `revoked` | 卸载 Agent 时已撤销许可。重装 Agent 不会恢复授权；若保留任务 ID 和失败原因，它们属于撤销前的最后一次尝试 |
| `failed` | 未进入包事务。核对下载、软件源、依赖和包锁；摘要不符时先核对上游构建，切勿绕过校验。排除问题并确认仍为空机后，从节点详情重新提交或重跑本机首装命令，生成新的任务 ID |
| `preparing`、`installing` | 正在准备或写包。若单元已消失且没有最终回执，按结果未知处理 |
| `blocked`、`unknown` | 检测到已有环境、无法确认空机或包事务结果不明。核对系统日志、`dpkg-query -s ocserv` 或 `rpm -qi ocserv` 和 `systemctl status ocserv.service`，保留现场，不手改许可或自动重装 |
| `success` | 已核实包与服务状态，许可已用完。即使手动卸包也不会重新授权 |

### 核对首次启动结果

先核对[首次配置授权](install.md#首次配置与启动)、当前数据库 ID 和最近的操作记录。预检拒绝时主配置保持原样。请检查原厂模板、服务覆盖文件、证书链、账号文件权限、`ip` 和 `ss`、IPv4 转发以及端口占用。已手工改过配置的节点请继续手动部署。

在节点主机查看服务状态、原厂备份和日志：

```sh
sudo systemctl show ocserv.service -p ActiveState -p UnitFileState -p MainPID
sudo find /etc/ocserv -maxdepth 1 -name '.ocpilot-before-*' -ls
sudo journalctl -u ocserv -u ocservpilot-agent -n 50 --no-pager
```

首次启动成功时状态为 `active`、`disabled`，单独确认自启后才为 `enabled`。若未出现自启按钮，请保持同一客户端在线并双向传输，等待完整采样。仅有空连接列表或单向流量时不会开放。会话已清理后请重新实连。

启动失败时，只有确认服务已停、配置仍是本次写入的内容，才会恢复原件。遇到「启动待核实」、自启失败或中断，先核对服务、监听和 `occtl` 输出，保留备份并在本机处理。Agent 不会自动停服、重启或重复执行。

### 断线后未生成连接日志

1. 在控制台「连接日志」按断开时间查询，核对页面标注的时区并输入完整用户名。Agent 入库后每 60 秒同步一次历史记录，等下一轮同步后重新查询。
2. 在节点主机检查生效的 `disconnect-script`；若串联了第三方脚本，确认其仍会[调用项目 Hook](node.md#串联已有断线脚本)且已执行 `occtl reload`。
3. 在节点主机运行 `sudo ls -la /var/spool/ocservpilot/disconnect/`。正常情况下文件会在 2 秒内被消费删除；若 `.json` 持续积压或出现 `.bad` 隔离文件，保留现场并查看 `ocservpilot-agent` 日志；若从未写入文件，检查 `ocserv` 日志。
4. 在节点主机运行 `sudo ocpilot doctor agent` 检查 HTTPS 认证与数据库 ID。连接恢复后，Agent 会自动补传积压记录。

### 诊断跳过 TUN 检查

`occtl --json show users` 没有 `connected` 状态的连接时，`doctor agent` 会输出 `[跳过] 无在线连接，跳过 TUN 检查`。

用 VPN 客户端连入节点，在节点主机确认 `sudo occtl --json show users` 列出该会话后重跑 `sudo ocpilot doctor agent`。若报 `TUN sysfs 读取失败`，请核对 Agent 与 `ocserv` 是否共享网络命名空间，以及 `ocservpilot` 账户对 `/sys/class/net/<Device>/` 的读取权限。

### 时钟偏差超过 30 秒

扣除半程网络延迟（`RTT / 2`）后偏差仍超过 30 秒时，控制台「节点」页与 `doctor agent` 均会告警。分别在中心主机与节点主机运行 `timedatectl status` 修复时间同步服务，同步恢复后观察下一次心跳偏差并复查诊断。

### 数据库 ID 待确认

中心用数据库 ID（节点世代）区分同一节点先后使用的本地数据库。看到「数据库待确认」时，先核对节点身份、`database` 路径与备份：

- 误用了新建空库时，在节点主机停止 `ocservpilot-agent`，恢复原数据库（含 `-wal`、`-shm`）后重新启动。
- 确认换用新库时，在控制台「节点」页展开详情，核对当前与待确认的数据库 ID 后点击「确认新数据库 ID」。中心保留原历史流量并将旧世代退休，后续只接收新库上报。

### Token 丢失或认证失败

先检查 `agent.json` 的 `server` 地址、`node_id`、CA 证书链，以及反向代理是否透传了 `Authorization` 请求头。

Token 遗失时，在控制台「节点」页点击「轮换 Token」（旧值立即失效）。你可以复制弹窗中的 `--update-token` 命令到节点主机运行，或在节点主机用 `sudoedit /etc/ocservpilot/agent.json` 填入新 Token（保持 `root:ocservpilot 0640`），再执行 `sudo systemctl restart ocservpilot-agent` 并核对心跳。

### 核对模板与 sudo 日志静默

日常 `doctor` 不读取 `journald`，也不主动触发 `sudo` 拒绝。随包模板一致性、`privileged collect` 三项采集无成功与无 `pam_unix(sudo:session)` 日志、同账户拒绝对照可见性，均由发布阶段的[隔离验收](../tests/acceptance/README.md#隔离验收范围)验证。若曾手动改动过宿主机 `sudoers` 或 Hook 文件，请与仓库 `deploy/` 下的模板核对。

## 节点状态与连接详情

> [!NOTE]
> 以下功能位于 `main` 分支。已发布的 `v0.1.2` 尚未包含节点 `ocserv` 运行状态、活跃连接详情弹窗及统一 IPv4 过滤。

### 服务状态与认证失败增量

Agent 启动时及此后每 60 秒查询一次 `occtl --json show status`。在「节点」页展开节点可查看 `ocserv` 启动时间、运行时长、本次启动以来的认证失败次数和封禁 IPv4 数。

心跳正常但服务状态满 90 秒未刷新时，页面标记「服务状态未更新」。检测到 `ocserv` 重启后，「近期重启」提示保留 10 分钟。同一次启动周期内，连续两次间隔未达 90 秒且计数未回退的有效采样之间，页面会显示新增认证失败次数与采样秒数。

### 封禁数显示 — 与 0

控制台只展示连接与封禁中的 IPv4 地址（`occtl --json show ip bans` 返回的 IPv6 条目会被过滤）。封禁列表未满 90 秒、无损坏记录且不含 IPv4 地址时显示 `0 个`；列表未上报、满 90 秒未更新或含损坏记录时，节点详情显示 `—`（「运维」页同时提示跳过的异常条数）。若解封提示重复提交或状态已变化，刷新页面重新核对即可。

### 连接详情字段缺失

在「活跃连接」点击「详情」可查看单次采样捕获的 DTLS/TLS 套件、MTU、CSTP/DTLS 压缩、`User-Agent`、用户组、虚拟主机及 RX/TX 限速。弹窗打开期间列表暂停自动刷新，关闭后立即重新拉取。

单次心跳超过 `4 MiB` 时，Agent 会自动省略扩展详情以保基础状态上报，弹窗提示「心跳容量不足，本次仅上报基础信息」。旧版 Agent 或当前 `ocserv` 未输出的字段显示为 `—`（DTLS 未建立或未上报显示 `未上报`），不表示零值或未启用。这些诊断字段只保存在中心内存，不参与流量入账。
