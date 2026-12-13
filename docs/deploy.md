# OcservPilot 部署和验收

**先升级中心，再升级 Agent。** M5 增加了在线累计字节，M6 增加命令就绪和结果字段，旧中心严格拒绝未知字段。同机共用一个二进制，升级时先停 Agent，中心重启并验证后再启动 Agent。安装脚本只管理 OcservPilot，不改 ocserv 配置、不重启 VPN。

## 准备发布包

在干净的源码目录用 go.mod 指定的 Go 工具链运行 `sh deploy/package.sh`，生成 `ocservpilot-linux-amd64.tar.gz` 和 `ocservpilot-linux-arm64.tar.gz`。在可信渠道核对来源和 SHA-256，按目标架构解压到仅管理员可写的目录，在解压根目录执行下列命令。目标机需要 systemd、Bash、sudo、系统 CA 和独立服务账户。使用原生 ocserv 的 Debian 12/13、Ubuntu 22.04/24.04 均待[逐版实测](m2-validation.md)，构建成功不作为兼容性记录。

## 中心先初始化管理员

```sh
sudo bash deploy/install.sh install server
sudo -u ocservpilot-server /usr/local/bin/ocservpilot admin reset-password
sudo /usr/local/bin/ocservpilot doctor server
sudo systemctl enable --now ocservpilot-server
```

中心配置可选 `"listen":"127.0.0.1:8080"`（默认值），只接受回环 IP 和非零端口。改动后同步更新反向代理并重启中心。流量查询向外取整到覆盖所选区间的 UTC 小时桶，审计查询保留分钟精度。

密码在终端隐藏输入两次。以后重置会撤销全部旧登录。中心账户无 sudo 授权。让 Caddy 或 Nginx 终止 HTTPS，所有路径原样反代到本机 8080，保留 Authorization 和 Cookie，禁用缓存及敏感头日志，请求体上限至少 4 MiB。例如 Caddyfile：

```text
pilot.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

换成实际域名，验证证书链后登录，在节点管理创建节点。立即安全保存一次展示的 node_id 与 Token。丢失时轮换后更新节点配置、重启 Agent，旧值立即失效。

## 节点接入和诊断

先由管理员核对 `use-occtl`、默认控制套接字、`/usr/bin/occtl`（缺失时使用 `/usr/sbin/occtl`）、运行网络命名空间和原生断线脚本。运行 `sudo bash deploy/install.sh install agent`。默认检查 `/etc/ocserv/ocserv.conf`，自定义路径用 `sudo OCSERV_CONF=/实际路径 bash deploy/install.sh install agent`，升级、卸载也传同一路径。

1. 在 `/etc/ocservpilot/agent.json` 填写 HTTPS 源地址（无子路径）、数字 node_id 和 Token。保留 database；配置为 root:ocservpilot 0640。不要把 Token 放入 URL、命令行或日志。
2. 没有断线脚本时，管理员在 ocserv 配置设置 `disconnect-script = /etc/ocservpilot/disconnect-hook`。已有脚本时保留原入口，在其正常路径中以原环境调用该包装脚本，保留原有退出码、参数和顺序。检查所有附加配置及脚本后按目标版本手册使变更生效。包装脚本与父目录由 root 控制，Spool 为 root:ocservpilot 0770。现场核对事件落盘、消费和审计。
3. `sudo visudo -c`、`sudo -l -U ocservpilot` 核对完整授权，只允许无密码运行固定的 `privileged collect` 和 `privileged execute`。仅 collect 关闭成功日志与 PAM 会话。不要给 Agent 设置 NoNewPrivileges、私有网络、额外 sudo 或读系统日志权限。中心独立账户和同名组不得与 Agent 共用。
4. `sudo systemctl enable --now ocservpilot-agent`，等首次心跳绑定世代后执行 `sudo /usr/local/bin/ocservpilot doctor agent`。失败查看 `sudo journalctl -u ocservpilot-agent -n 50`，中心同理。若世代待确认，先核实数据库来源，再在节点管理确认；旧世代将退休。

doctor 由 root 校验安装文件并切换到服务账户读取配置、现有数据库和 sysfs。Agent 用空历史批次验证 TLS、Token、世代与中心时间，不注册世代、不触发运维。扣除半程延迟后偏差超过 30 秒只告警。无在线连接时字段和 TUN 标为未验证，接入真实客户端后复查。

doctor 以服务身份实际执行 users、status、bans，用 `sudo -n /usr/bin/true` 检查额外 root 命令被拒。该请求可能在认证阶段退出，因此另用 `sudo -n -u ocservpilot /usr/bin/true` 作同账户策略拒绝对照，可能触发系统拒绝通知。管理员按窗口和 PID 查 journal。检查失败或日志缺对照返回非零；只有 auth.log 时按 [M2 步骤 3](m2-validation.md) 人工复核。doctor 不执行踢人、解封或重载。

## 升级、卸载和清除

- 先停止待升级角色，备份配置、角色目录和 Agent Spool，保留属主、权限和数据库伴随文件。旧版平铺的 `/var/lib/ocservpilot/{server,agent}.db` 需停服后连同存在的 `-wal`、`-shm` 一并移入同名角色子目录，修改对应 JSON 的 database。父目录 root:root 0755，子目录分别归 ocservpilot-server、ocservpilot，0700。核对属主和世代，禁止用空库替代。
- 从新包执行 `sudo bash deploy/install.sh upgrade server`，`sudo systemctl start ocservpilot-server`，执行中心 doctor 并验证登录。再对 agent 重复。首次启动执行迁移，配置、数据库和世代沿用原值。升级前后比对节点世代、小时累计和待传进度；遇版本回退先核对备份，勿删除库或修改 revision。
- 先解除所有配置、串联脚本中的 Hook 引用并使变更生效，核对待传数据已确认。执行 `sudo HOOK_DETACHED=yes bash deploy/install.sh uninstall agent` 或 `sudo bash deploy/install.sh uninstall server`。默认保留配置、数据库、Spool 和账户；另一角色仍安装时保留程序。节点永久下线时在中心吊销 Token。
- 仅在确认可永久丢弃数据后将 `uninstall` 改为 `purge`，删除该角色配置和数据目录，Agent 还删除断线 Spool。账户保留。重装 Agent 会产生新世代。

## 本地回归

日常运行 `CGO_ENABLED=0 go test -count=1 -timeout=50s -skip '^TestAcceptance' ./...`，仅需 Go 和本机回环网络。隔离验收先执行同一组回归，通过后才启动虚拟机。只打包当前架构可运行 `sh deploy/package.sh "$(go env GOARCH)"`。

## 隔离验收

[隔离验收工作流](../.github/workflows/acceptance.yml) 进入默认分支后，在 Actions 手动选择待测提交所在分支或标签。`ocserv_version` 填 `ocserv-pkg` 正式版标签（如 `1.6.1`），留空统一解析最新正式版。优先从此前正式版升级，尚无正式版时使用 `65f14dd`。无可安装基线时仅做同版演练，跨版验收记 `UNVERIFIED`。

八台独立 Runner 各启动一台虚拟机，amd64 使用 KVM，arm64 使用 TCG。[镜像清单](../tests/acceptance/images) 沿用 [ocserv-pkg 的固定版本与摘要](https://github.com/GentleKingson/ocserv-pkg/blob/4fcd137c018889ea7e7072831c66587c4ae0cb89/tests/acceptance/images) 中四个目标系统。更新时需核对官方镜像摘要。`setup.sh`、`guest.py` 会改变测试机网络、证书、配置和服务，仅供该虚拟机使用。

以 `gate` 为准。每轮 `vm-系统-架构-次数` 保存脱敏的 `report.json` 和六页截图，`summary` 保存 `summary.json` 与 `junit.xml`，保留 30 天。`guest` 记录真实链路；`controlled` 在目标机运行静态 Go 测试，特权调用由 chroot 内的记录器计数；浏览器跨日数据通过历史同步接口构造。流量数组按上传、下载排列，`ratio` 为有符号差除以已计值，未采样时为 `null`。压缩下载和重连用相同可压缩内容复核差异。

仅明确的下载连接故障或缺少 KVM 设备换新 Runner 重试一次。校验失败、产品错误、证据缺失均不重试。缺任一环境或最终有 `FAIL`、`BLOCKED`、`UNVERIFIED` 时整体验收失败。

`CGO_ENABLED=0 go test -count=1 -timeout=50s ./server -run '^TestAdmin$'` 通过 HTTP 处理器覆盖登录、六页渲染、节点创建、命令及结果确认。四个目标系统分别在隔离机演练安装、同机隔离、升级、保留卸载和重装，执行两端 doctor，再按 [M2 验收](m2-validation.md) 记录版本、真实字段、压缩差、容差、授权与 PAM 证据。

用真实浏览器经 HTTPS 检查总览趋势和 10 秒刷新、节点时钟与 Token 轮换、在线累计与速率、流量跨日聚合和排行、断线审计差额、运维列表与结果。仅用可丢弃的测试连接和封禁，逐项复核按连接及用户名踢出、解除指定 IP、`occtl reload` 的实际效果与日志。按 [MVP 核心样本](mvp-plan.md#7-实施顺序与验收) 复核断网补传、迟到断线、过期、重放和目标变化。仅保存脱敏记录。
