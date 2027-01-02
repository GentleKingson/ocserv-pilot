[部署手册](deploy.md) / 一键安装

# 一键安装

开始前先核对[主机环境要求](../README.md#1-准备主机)。

> [!TIP]
> 中心已在运行时，直接跳至[从控制台接入节点](#从控制台接入节点)。

## 安装中心

按中心主机的反向代理方案选择以下其中一种命令。脚本默认拉取最新正式版，核对 SHA-256 摘要及包元数据后交由 APT 或 DNF 安装；如需安装指定版本，在 `server` 后追加 `--version X.Y.Z`。EL 主机须选择带 RPM 的发布，见[安装候选版](#安装候选版)。

### 自动配置 Caddy

确认域名已指向本机且 TCP 80、443 端口空闲。在中心主机的交互终端执行，将 `pilot.example.com` 换成你的域名（不带协议或端口）：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com
```

按提示回车，出现密码提示后输入两次管理员密码（需要 `runuser` 与 `/dev/tty`，输入不回显）。终端输出 `Server 已启动` 与 `Caddy 已配置` 后，等待证书签发，再打开 `https://pilot.example.com` 登录。

### 使用已有反向代理

在中心主机的交互终端执行：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --skip-caddy
```

完成管理员密码设置后，终端输出 `Server 已启动`。随后按[配置 HTTPS 反向代理](server.md#配置-https-反向代理)将外部 HTTPS 请求转发至中心回环地址（默认 `127.0.0.1:8080`）。

### 使用交互菜单

在中心主机的交互终端执行：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
```

选择 `1) 安装 Server`，按交互提示决定是否配置 Caddy 并设置管理员密码，看到 `Server 已启动` 后即可访问控制台。

## 从控制台接入节点

> [!WARNING]
> 安装命令含仅展示一次的节点 Token。参数虽经标准输入传给 `sudo bash`（不进入进程参数列表），但剪贴板、Shell 历史和录屏仍可能留存明文。只在可信终端执行并关闭命令跟踪；高敏感环境请改用[手动接入节点](node.md)。

1. 用节点可访问的 HTTPS 地址登录控制台，打开「节点」并点击「添加节点」，输入名称后复制完整命令。若弹窗未生成命令（如未注入发布版本号的开发构建），改走[手动接入节点](node.md)。
2. 核对中心地址、节点 ID 及[主配置路径](#配置断线-hook)，在节点主机粘贴执行。
3. 脚本检查 `occtl`、写入 `/etc/ocservpilot/agent.json`（`root:ocservpilot 0640`）、配置断线 Hook 并启动 `ocservpilot-agent`。回到控制台「节点」页，看到「最后心跳」更新即表示接入成功。

### 新主机先接入 Agent

主分支支持在未安装 `ocserv` 的主机上先启动 Agent。使用包含此功能的发布包，先升级中心；旧版或未注入打包版本的控制台没有这些选项。**若要从控制台安装 ocserv，首次接入前请直接按[控制台首装](#从控制台首装-ocserv)操作。**

1. 确认主机没有其他路径或自定义服务运行的 `ocserv`。在「添加节点」选择「新主机，仅安装 Agent」，复制命令到节点主机执行。命令带 `--allow-ocserv-install`，不带 `--ocserv-version`，不会授予中心安装软件的权限。脚本和 Agent 均锁定为中心版本。不要附加 `OCSERV_CONF`。
2. 脚本核对包状态、常用程序与配置路径、进程和 `ocserv.service`。发现已有安装、残留或查询失败时停止，请先核对现场。通过后脚本写入 Agent 配置并启动服务，不创建或改写 `ocserv` 配置。中断后可用同一命令继续。
3. 在「节点」确认「最后心跳」更新、状态为「在线 · ocserv 未安装」。Agent 每 10 秒发心跳，每分钟复查包和服务。装好软件包但服务尚未启动时，页面显示「已安装，未启动」，展开节点可核对系统、架构和包版本。等待期间连接数显示「—」，不参与速率汇总。
4. 在节点上安装和配置 `ocserv`，启用 `use-occtl = true` 并[配置断线 Hook](node.md#配置断线-hook)。校验配置后启动 `ocserv.service`，无需重装或重启 Agent。首次有效采样入库后，该数据库永久进入常规监控，以后停服仍报采集异常。

### 从控制台首装 ocserv

主分支提供此可选入口，须使用包含首装功能的同版中心、安装脚本和 Agent 包。**只装一次 `ocserv-pkg` 的 `1.6.1-3` 和系统依赖，不启动 VPN，不设置开机自启。** 已有节点、手动安装 Agent、更新 Token 和升级均不追加许可。

在新节点上准备好可用的 APT 索引或 DNF 软件源。支持 Debian 12/13、Ubuntu 22.04/24.04、Rocky Linux 和 AlmaLinux 9/10 的 amd64、arm64。EL 请先准备 EPEL、CRB。Agent 不添加软件源；请勿同时手工装包或升级。

1. 确认没有自定义安装的 `ocserv`。在「节点 → 添加节点」选择「新主机，允许首次安装 ocserv」。核对命令带有 `--allow-ocserv-install --ocserv-version 1.6.1-3`，在新主机上执行，不要附加 `OCSERV_CONF`。
2. 脚本检查空机后，为 `ocservpilot` 账户增加一条精确的 sudo 授权，把许可绑定到中心地址、节点 ID 和版本。看到「一次性首装许可」和「Agent 已启动」后，等待「最后心跳」更新。此时尚未安装 `ocserv`。
3. 展开节点详情，核对系统、架构和目标版本，点击「安装 ocserv」，再次确认节点名称和版本后点击「确认安装」。前往「运维 → 操作记录」查看进度。安装与 Agent 升级不能同时提交。
4. 操作记录显示「成功 · 软件包已核实」，节点显示「ocserv 已安装，待配置」。可按下节单独授权首次配置。手动配置时，请先核对证书、认证和网络，启用 `use-occtl = true` 并[配置断线 Hook](node.md#配置断线-hook)，再自行启动服务。Agent 会自动开始采集。

### 首次配置与启动

主分支提供此功能，需使用包含该功能的同版中心、Agent 包和安装脚本。仅限本项目首装成功、未进入常规监控、仍用原厂配置的单实例。仅有首装许可时，中心无权修改配置。

新主机可在上节第 1 步选择「新主机，允许首装与首次配置」，核对接入命令额外带有 `--allow-ocserv-configure`。**若已完成首装但未授权首次配置**，在节点主机使用与 Agent 同版的 `install.sh` 补授：

```sh
sudo bash install.sh authorize-configure
```

看到「已授予 ocserv 首次配置权限」后，等下一次心跳。两种授权方式都不会直接启动 VPN。

1. 在节点主机准备系统信任、域名匹配的证书链和私钥，例如 `/etc/ocserv/tokyo.crt` 和 `/etc/ocserv/tokyo.key`。用 `ocpasswd -c /etc/ocserv/passwd 用户名` 创建首个账号。使用 root 持有的普通文件，证书 `0644`，私钥和密码文件 `0600`，不使用符号链接。
2. 在节点安装 `iproute2`（EL 为 `iproute`），启用 IPv4 转发，准备回程路由或 NAT，并在防火墙和云安全组放行所选 TCP、UDP 端口。同机 Caddy 已占用 443 时选择其他端口。Pilot 不更改网络规则。
3. 展开「节点」详情，点击「配置并首次启动」。填域名、证书标识（如 `tokyo`）、同一监听端口、连接上限、IPv4 地址池和 DNS。分流填写 1 至 32 个目标网段；全隧道须勾选确认。点击「预检并预览」，只测试候选文件，不替换主配置。失败时修正提示的项目并重新预检。
4. 核对出口和配置差异，在 5 分钟内确认首次启动。节点复检后备份并替换 `/etc/ocserv/ocserv.conf`，保留本机 `plain` 认证，移除测试 CA，配置断线 Hook。此时开机自启仍关闭。重启节点、重新预检或现场变化后，请使用新预览。
5. 看到「服务运行中，待实连」后，用 VPN 客户端验证 DNS 和路由，保持连接并双向传输，等待 Agent 采样。看到「已采集双向流量」后可单独确认「设置开机自启」。断开后核对「连接日志」。结果见「运维 → 操作记录」和[首启排错](troubleshooting.md#核对首次启动结果)。

如需撤销剩余权限，在节点主机执行以下命令。撤销后不能重新发放这份许可，不会停服、还原配置或取消已设置的自启。

```sh
sudo bash install.sh revoke-configure
```

看到「已撤销 ocserv 首次配置权限」后，等待心跳更新，节点详情将不再提供首启操作。

### 在节点本机首装 ocserv

也可以在完成[从控制台首装 ocserv](#从控制台首装-ocserv)的第 1、2 步后，直接在节点主机执行以下命令，跳过网页提交。两种方式共用一次许可，本机发起的任务不写入中心操作记录。

```sh
python3 -I -c 'import json,time,uuid; print(json.dumps(dict(ID=str(uuid.uuid4()), Version="1.6.1-3", Deadline=time.monotonic_ns()+60000000000)))' | sudo /usr/bin/ocpilot-agent privileged install-ocserv
```

命令只等待临时服务启动。Agent 从固定的 GitHub 发布下载本机包，核对内置 SHA-256、包名、版本和架构，预取依赖并再次确认主机仍为空机。在节点主机查看回执与服务状态：

```sh
sudo cat /etc/ocservpilot/ocserv-install.json
systemctl show ocserv.service -p ActiveState -p UnitFileState
```

`state` 为 `success` 且服务为 `inactive`、`disabled` 时，软件包已装好。软件包会写入默认配置，RPM 还可能生成自签名证书。请自行核对证书、认证、网络和断线 Hook，再启动服务。其他状态见[首装排错](troubleshooting.md#核对-ocserv-首装结果)。

### 版本选择与 Token 轮换

接入已有 `ocserv` 且未选择 Tuner 授权时，正式版中心查询 GitHub 最新正式版，候选版（RC）中心从最近 100 条发布中选取发布时间最新的 RC；查询超过 3 秒或失败时，弹窗会标明回退为中心当前版本。命令中的脚本标签与 `--version` 均锁定为所选版本。选择 Tuner 授权时使用中心当前版本。

在控制台轮换 Token 后旧值立即失效。新命令改用 `--update-token` 与中心版本，只更新凭据并重启 Agent，不会升级软件包或改变数据库 ID。双端版本不一致时，可将命令中的脚本标签与 `--version` 一并改为节点已装版本，或[手动修改配置文件更新 Token](troubleshooting.md#token-丢失或认证失败)。

## 诊断与预览性能调优

主分支支持在正常采集的 Linux amd64、arm64 节点按需调用 [ocserv-tuner v0.2.2](https://github.com/GentleKingson/ocserv-tuner/releases/tag/v0.2.2)。先升级中心，再使用包含此功能的 Agent 发布包、默认数据库和同版 `install.sh`。**安装会写入工具和 systemd 恢复保护；诊断与预览不会改写 ocserv 配置或内核参数。** 当前没有远程应用、保留或撤销操作。

在「添加节点」中，性能调优默认不授权。按需选择「快速诊断与服务预览」，需要安装时另勾选安装授权。接入命令只设置权限。已有节点可在节点主机运行以下命令，允许安装、快速诊断和服务预览：

```sh
sudo bash install.sh authorize-tuner --allow-tuner-install --allow-tuner
```

看到「已按指定选项设置全部 Tuner 权限」后，等待下一次完整心跳。**每次授权都替换全部 Tuner 权限**：已有工具可省略 `--allow-tuner-install`；只允许安装可省略 `--allow-tuner`。仅当整台主机专用于 VPN 时，才在 `--allow-tuner` 后添加 `--dedicated-host`，允许另行预览整机网络参数。轮换 Token 和升级不会扩大权限。

1. 展开节点详情，核对节点和版本后确认「安装 Tuner」。Agent 从固定的 GitHub 发布下载，使用内置 Ed25519 公钥验证清单签名，再核对归档、文件摘要与版本。安装会启用恢复单元并添加 `ocserv.service` 启动检查，不重启 VPN。若已装其他版本或文件内容不同，保留现场，需在节点核对。安装中断后可补装缺失的同版文件。
2. 选择「快速诊断」，查看运行实例数、诊断项、缺失数据和恢复保护。缺少保护时仅可诊断。可在节点运行 `sudo ocpilot doctor agent` 核对授权和单元，修复后重新诊断。若报告存在活动事务，请先在节点核对该事务。
3. 选择「调优预览」。默认预览 ocserv 服务，模式默认为均衡。按 **VPN 客户端视角**填写下载、上传 Mbps、典型 VPN 往返延迟（毫秒）和预计并发连接数。不要用 Agent 到中心的心跳延迟。整机网络需单独选择、单独采样。
4. 点击「采样并预览」，等待约 20 秒采样和心跳回报。查看预计峰值、预算、原值、建议值与生效时机。只有「将修改」对应 Tuner 的实际计划操作，数量可以为零。最近报告自任务创建起展示 5 分钟，过期或变更输入需重新采样。操作记录可核对任务 ID 和结果。

要收回全部权限，在节点主机运行：

```sh
sudo bash install.sh revoke-tuner
```

看到「已撤销 Tuner 权限」后，下一次心跳将移除入口。撤权保留 Tuner 和恢复设施。

## 配置断线 Hook

脚本默认读取 `/etc/ocserv/ocserv.conf`，不会检索 `ocserv` 的进程启动参数。主配置位于其他路径时，将安装命令末尾的 `sudo bash` 替换为：

```sh
sudo OCSERV_CONF=/etc/ocserv/custom.conf bash
```

配置文件及各级父目录须由 `root` 控制。脚本按配置现状执行不同动作，全程不重启 `ocserv`：

| 主配置现状 | 脚本处理方式 |
| --- | --- |
| 无 `disconnect-script`、`include` 或分段配置 | 同目录生成 `.bak.随机后缀` 备份，追加 Hook 并经 `ocserv --test-config` 通过后原子替换，执行 `occtl reload` |
| 仅含与项目模板一致的 Hook 行 | 直接跳过，不重复添加 |
| 含第三方脚本、`include` 附加配置，或路径与权限不合规 | 保留原文件并继续启动 Agent，终端输出提示，需按[手动配置断线 Hook](node.md#配置断线-hook)串联 |

语法检查未通过时原配置不变。`occtl reload` 失败时脚本自动还原备份；若期间有人并发编辑了配置，脚本会停止还原以防覆盖改动。

## 重复执行与中断恢复

选择「允许首次安装 ocserv」时，脚本在安装 Agent 包前将中心地址、节点 ID、Agent 版本和 ocserv 版本写入 `/etc/ocservpilot/.agent-install.json`，不记录 Token。若装包后配置仍是初始模板，请重跑原命令。脚本会重新检查空机和安装记录；记录缺失、参数不符或已有 Agent 数据库时不会签发许可。

首次安装期间，脚本创建 `/etc/ocservpilot/.<角色>-installing` 记录进度，服务成功启动后删除该目录。重复执行同一命令的处理规则如下：

| 情形 | 脚本行为 |
| --- | --- |
| 首次安装中断，重跑同版本 | 中心未设密码则继续初始化密码；Agent 配置仍为初始模板则继续写入配置并启动 |
| 同版本已装妥，未轮换 Token | 保留配置、密码、Token、Hook 与服务进程；中心按本次选项核对或补配 Caddy |
| 执行 `--update-token` 命令 | 核对中心地址与 `node_id` 一致后更新 Token 并重启 Agent；尚未安装时按首次安装处理 |
| 中心地址或 `node_id` 不一致 | 报错并拒绝覆盖 |
| 已装其他版本或存在残留数据 | 中止执行，按[升级服务](upgrade.md)或[卸载与清除数据](uninstall.md)手动处理 |

## Caddy 自动配置范围

`--domain` 读取 `server.json` 的监听地址（默认 `127.0.0.1:8080`），向 Caddy 添加反向代理站点。主机未装 Caddy 时从已启用的 APT 或 DNF 软件源安装；已有 `caddy.service` 时直接复用，不升级 Caddy 也不改动既有站点与证书。EL 主机先用 `dnf info caddy` 确认有安装候选；如无候选，请自行准备匹配的 EPEL 或使用 `--skip-caddy`，脚本不会添加仓库。

`caddy.service` 启动与重载的 `--config` 必须指向同一普通 Caddyfile。使用 `caddy-api`、JSON 配置或符号链接时，请改用 `--skip-caddy`，两者不能同时指定。

脚本先通过 `caddy adapt` 展开 `import` 排查同名或通配符站点冲突，在原目录备份为 `.ocservpilot-backup.*`，经 `caddy validate` 校验通过后再替换并启动或重载；失败时自动还原（并发修改时保留现场）。备份可能含其他站点凭据。

此前以 `--skip-caddy` 安装的中心，可重跑带 `--domain` 的命令补配站点。更换域名或中心端口需手动修改 Caddyfile。在中心主机运行 `sudo journalctl -u caddy -b` 可查看证书签发进展。

## 安装日志

运行进度输出到标准错误，执行结果输出到标准输出。非终端环境或设置 `NO_COLOR=1` 后输出纯文本，Agent 可在无终端环境非交互安装。

安装失败时，在目标主机查看终端提示的 `/var/log/ocservpilot-<角色>-install.*`（含摘要校验及包管理器输出，权限 `0600` 仅 root 可读，不含密码和 Token）或 `/var/log/caddy-install.*`。对外贴出日志前仍需剔除私有软件源凭据。

## 安装候选版

未指定 `--version` 时脚本只安装最新正式版。真机验证候选版（RC）时，脚本标签与 `--version` 须指向同一 RC（`--version` 允许可选 `v` 前缀，RC 序号从 `1` 起且无前导零）。

`v0.1.3-rc.1` 只有 DEB。以下示例须等 `v0.1.3-rc.2` 发布后，在中心主机的交互终端执行，并替换域名：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/v0.1.3-rc.2/install.sh | sudo bash -s -- server --version 0.1.3-rc.2 --domain pilot.example.com
```

中心启动后，控制台生成的节点安装命令也会默认匹配同渠道最新 RC（执行前确认脚本标签与 `--version` 一致）。安装中断重跑时需保留版本参数。发版规范见[发布候选版与真机验收](../tests/acceptance/README.md#发布候选版与真机验收)。
