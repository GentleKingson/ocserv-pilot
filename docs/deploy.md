# OcservPilot 部署手册

首次部署可用[一键安装](#一键安装)。手动部署按[准备发布包](#准备发布包) → [部署中心](#部署中心) → [接入节点](#接入节点)操作。已有实例可直接查看[升级与卸载](#升级与卸载)、[诊断与排错](#诊断与排错)或[速查表](#速查表)。

## 一键安装

先核对[平台和主机条件](#准备发布包)。两端需要 curl，Agent 安装脚本使用 Python 3 标准库读写 JSON。下列命令任选一条，在带终端的中心主机执行。直接指定角色可跳过菜单，仍需交互输入两次管理员密码。脚本从 `/dev/tty` 读取输入。

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server
```

默认取最新稳定 Release，在 `server` 后追加 `--version X.Y.Z` 可指定已发布版本。脚本按 dpkg 架构下载 DEB，核对该版本的 SHA256SUMS、角色、版本和架构，再交给 apt 安装。Server 首装以服务账户初始化管理员，启用并启动服务。随后[配置 HTTPS 反向代理](#配置-https-反向代理)，指向默认的 `127.0.0.1:8080`。若初始化中断，按[手动步骤](#安装和初始化管理员)完成密码设置和启动。

### 从控制台接入节点

1. 用节点可访问的 HTTPS 地址打开中心。在「节点」添加节点，复制弹窗中的整条命令，到已启用 occtl 的 ocserv 主机执行。交互菜单的 Agent 选项也会指向这里。
2. 命令使用浏览器当前 HTTPS 源地址、节点 ID、`--token` 和中心 DEB 的版本，脚本取自同版本 Git 标签。源码开发构建无发布版本时请[手动接入](#接入节点)。旧标签缺少脚本时也请使用手动方式。版本仅用于选择安装包，心跳和认证协议保持原样。
3. Agent 首装检查 occtl，写入 `root:ocservpilot 0640` 的配置，处理断线 Hook，启用并启动服务。脚本检查 systemd 状态。到「节点」查看首次心跳确认上线，按[启动并验证](#启动并验证)检查真实连接和断线入账。

**保护凭据**。Token 和命令只在签发或轮换时显示。复制命令通过标准输入向 sudo Bash 传递参数，避免在 sudo 参数中记录 Token。剪贴板、Shell 历史、终端录屏或输入审计仍可能留存明文。仅在可信终端执行，关闭命令跟踪，避免粘贴到工单、日志或聊天。直接以命令行参数调用脚本还会暴露进程参数，敏感环境建议手动编辑配置。

| 执行情形 | 处理方式 |
| --- | --- |
| 同版本 Server 或同中心、同节点的 Agent 普通重跑 | 保留配置、密码、Token、Hook 和服务状态 |
| 控制台轮换 Token | 旧值立即失效。复制新命令执行，`--update-token 新值` 单独使用，校验中心和节点后只更新 Token 并重启 Agent，保留数据库和世代。未安装时按首装流程执行 |
| 中心地址或节点 ID 不符 | 拒绝覆盖 |
| 已装其他版本或残留数据 | 停止，按[升级与卸载](#升级与卸载)手动处理 |

### 一键安装时的断线 Hook

首装优先使用 `OCSERV_CONF`，否则核对运行中的 ocserv 启动参数。ocserv 1.6.0 和 1.6.1 会清空进程参数，脚本通过 systemd 的 `busctl` 读取与主进程 PID 匹配的 `ExecStart`，只采用其中明确指定的配置路径。ocserv-pkg 默认指定 `/etc/ocserv/ocserv.conf`。自定义路径可将复制命令末尾的 `sudo bash` 改为 `sudo OCSERV_CONF=/实际路径/ocserv.conf bash`。请确认该文件和父目录由 root 控制。

- 无 Hook 时在同目录创建 `.bak.随机后缀` 备份，在临时副本追加项目 Hook。通过 `ocserv --test-config` 后替换原文件并执行 `occtl reload`。检查失败保留原文件，重载失败恢复备份并报错。修复后按[手动步骤](#配置断线-hook)完成接入及启动，脚本不会重启 VPN。
- 已有项目 Hook 时跳过。发现第三方 Hook、附加配置或无法确定主配置时，保留现场并继续启动 Agent，请[人工核对或串联](#配置断线-hook)。心跳上线后仍需验证断线事件。

## 准备发布包

| 主机 | 准备工作 |
| --- | --- |
| 构建机 | 仅源码打包需要 Go 1.26.0 或更高版本、sh、dpkg-deb |
| 两端目标机 | Linux amd64 或 arm64，Debian 12/13 或 Ubuntu 22.04/24.04，systemd、Bash、sudo、系统 CA |
| 中心 | 指向本机的域名，Caddy 或 Nginx 提供 HTTPS |
| 节点 | 原生安装并运行 ocserv，启用 `use-occtl` 和默认控制套接字，能通过 HTTPS 访问中心 |

从 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应角色、架构的 DEB 和同一版本的 `SHA256SUMS`。在空目录中核对来源和摘要，确认每个要安装的文件均显示 OK。以下以 0.1.0 为例。

```sh
dpkg --print-architecture
sha256sum --check --ignore-missing SHA256SUMS
```

源码打包运行 `sh deploy/package.sh 0.1.0`，在 `dist/` 生成四个 DEB 和摘要。只构建本机架构可在版本后追加 `"$(dpkg --print-architecture)"`。仅支持全新部署或 DEB 升级，不接管旧脚本安装。单独安装 DEB 时创建配置，不自动启用或启动服务。Agent 依赖 sudo 和系统 CA，ocserv 由管理员自行安装。

## 部署中心

### 安装和初始化管理员

```sh
sudo apt install ./ocservpilot-server_0.1.0_$(dpkg --print-architecture).deb
```

安装程序创建独立账户 `ocservpilot-server`。默认配置可直接使用。`/etc/ocservpilot/server.json` 展开默认监听地址后如下。

```json
{
  "database": "/var/lib/ocservpilot/server/server.db",
  "listen": "127.0.0.1:8080"
}
```

`database` 使用绝对路径。`listen` 只接受回环 IP 和非零端口。修改监听地址后，同步修改下方代理目标并重启中心。

用中心服务账户在终端初始化管理员密码。程序拒绝以 root 运行此命令。

```sh
sudo -u ocservpilot-server ocpilot admin reset-password
```

按提示输入两次管理员密码，终端会隐藏输入。登录时只需密码。以后执行同一命令可重置密码并撤销全部旧登录。

### 配置 HTTPS 反向代理

在中心主机任选一套配置，将 `pilot.example.com` 换成实际域名。浏览器和 Agent 共用该域名，所有路径原样转发。两套配置均放行最大 4 MiB 的请求体。若前面还有网关，也要放行至少 4 MiB，关闭缓存，并从日志中排除 Authorization、Cookie 和 Set-Cookie。

#### Caddy

将站点块加入 `/etc/caddy/Caddyfile`。Caddy 默认透传 Authorization 和 Cookie，标准反代默认不缓存响应。使用自动 HTTPS 时，确保域名解析和证书验证所需端口可用。

```caddyfile
pilot.example.com {
    request_body {
        max_size 4194304
    }
    reverse_proxy 127.0.0.1:8080
}
```

```sh
sudo caddy validate --config /etc/caddy/Caddyfile && sudo systemctl reload caddy
```

#### Nginx

先准备证书链和私钥。将以下站点块放入 `http` 下加载的文件（如 `/etc/nginx/conf.d/ocservpilot.conf`），替换证书路径。

```nginx
server {
    listen 443 ssl;
    server_name pilot.example.com;
    ssl_certificate /etc/letsencrypt/live/pilot.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/pilot.example.com/privkey.pem;
    client_max_body_size 4m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Authorization $http_authorization;
        proxy_set_header Cookie $http_cookie;
        proxy_cache off;
    }
}
```

```sh
sudo nginx -t && sudo systemctl reload nginx
```

### 检查并启动

```sh
sudo ocpilot doctor server
sudo systemctl enable --now ocservpilot-server
sudo systemctl is-active ocservpilot-server
```

确认输出 `active`，用浏览器访问 `https://pilot.example.com`，验证证书链并登录。进入「节点」创建节点，记下数字 `node_id`，安全保存**仅展示一次的 Token**。每台 Agent 使用独立的节点凭据。

## 接入节点

### 安装和填写配置

确认 `/usr/bin/occtl`（缺失时用 `/usr/sbin/occtl`）可执行，Agent 与 ocserv 处于同一网络命名空间。先检查在线用户查询能否成功，再安装。

```sh
sudo occtl --json show users
sudo apt install ./ocservpilot-agent_0.1.0_$(dpkg --print-architecture).deb
sudoedit /etc/ocservpilot/agent.json
```

卸载时默认检查 `/etc/ocserv/ocserv.conf`。使用其他路径时，先看[自定义配置路径](#自定义-ocserv-配置路径)。

```json
{
  "database": "/var/lib/ocservpilot/agent/agent.db",
  "server": "https://pilot.example.com",
  "node_id": 7,
  "token": "REPLACE_WITH_NODE_TOKEN"
}
```

| 字段 | 填写方式 |
| --- | --- |
| `database` | 节点本地 SQLite 文件的绝对路径，保留安装默认值 |
| `server` | 中心 HTTPS 源地址，可带端口，去掉子路径、查询参数和片段 |
| `node_id` | 「节点」中的正整数 ID，JSON 中直接写数字 |
| `token` | 用该节点的完整 Token 替换占位符。明文仅写入配置文件，避开 URL、命令行和日志 |

检查配置权限和 sudo 授权。

```sh
sudo stat -c '%U:%G %a' /etc/ocservpilot/agent.json
sudo visudo -c
sudo -l -U ocservpilot
```

预期为 `root:ocservpilot 640`（权限 `0640`）。免密授权仅含固定的 `privileged collect` 和 `privileged execute`。保留随包提供的 systemd 和 sudoers 设置，Agent 需要调用 sudo 并读取宿主机 TUN 计数。系统日志由管理员检查。

### 配置断线 Hook

手动安装 DEB 保留现有 ocserv 配置。先检查主配置及附加配置中的 `disconnect-script`，按实际情况选择一种接法。

**首次配置**时，在生效的 ocserv 配置中加入一行。

```ini
disconnect-script = /etc/ocservpilot/disconnect-hook
```

**已有脚本**时，假设原入口为 `/usr/local/sbin/vpn-disconnect`。新建 `/usr/local/sbin/ocserv-disconnect-chain`，将第二行路径换成原入口。先运行原脚本，再用同一套环境变量调用随包安装的 Hook，最后返回原脚本的退出码。

```sh
#!/bin/sh
/usr/local/sbin/vpn-disconnect "$@"; rc=$?
/etc/ocservpilot/disconnect-hook; exit "$rc"
```

```sh
sudo chown root:root /usr/local/sbin/ocserv-disconnect-chain
sudo chmod 0755 /usr/local/sbin/ocserv-disconnect-chain
```

确保脚本和父目录由 root 控制。把原配置行替换为下行，保留原脚本文件和随包安装的 Hook。

```ini
disconnect-script = /usr/local/sbin/ocserv-disconnect-chain
```

按所用 ocserv 版本的手册使配置生效。安装程序不会重启 VPN 服务。

### 启动并验证

```sh
sudo systemctl enable --now ocservpilot-agent
sudo systemctl is-active ocservpilot-agent
```

确认服务为 `active`。在「节点」等到首次心跳，中心会把该节点与本地数据库的标识（世代）绑定。接入一个真实测试客户端，再运行诊断。

```sh
sudo ocpilot doctor agent
```

在「活跃连接」确认该连接和上下行计数。断开测试客户端后，Hook 将事件写入 Spool，Agent 入库后删除事件文件。等下一轮历史同步，在「连接日志」核对断线时间、最终计数和差额。

## 升级与卸载

### 先升级 Server，再升级 Agent

旧中心会拒绝新 Agent 上报的未知字段。升级前记录节点世代、小时流量和待传进度。从 Releases 下载并校验新版包，以下以 0.1.1 为例。普通 `apt upgrade` 无法发现 Releases 上的新版本。服务运行中会拒绝升级或同版重装。停服后安装保留配置和开机自启状态，需手动启动。

1. 在中心执行 `sudo systemctl stop ocservpilot-server`。备份中心配置和数据目录，保留属主、权限、数据库及伴随文件。
2. 在新包目录执行以下命令。首次启动会迁移数据库。检查诊断结果，登录确认节点和历史流量可见。

   ```sh
   sudo apt install ./ocservpilot-server_0.1.1_$(dpkg --print-architecture).deb
   sudo systemctl start ocservpilot-server
   sudo ocpilot doctor server
   ```

3. 逐台执行 `sudo systemctl stop ocservpilot-agent`，备份节点配置、数据目录及 Spool。
4. 从新包升级节点，等心跳恢复后执行诊断。比对世代、小时累计和待传进度，确认补传正常再处理下一台。

   ```sh
   sudo apt install ./ocservpilot-agent_0.1.1_$(dpkg --print-architecture).deb
   sudo systemctl start ocservpilot-agent
   sudo ocpilot doctor agent
   ```

### 同机部署

使用同一版本的包依次安装两个角色。`update-alternatives` 管理 `/usr/bin/ocpilot`，自动模式优先 Server（20），其次 Agent（10）。分批升级期间可直接调用 `/usr/bin/ocpilot-server` 或 `/usr/bin/ocpilot-agent`，子命令不变。中心账户 `ocservpilot-server` 和节点账户 `ocservpilot` 各有专用组和独立数据目录。仅节点账户获得受限 sudo 授权。Agent 仍通过证书有效的 HTTPS 域名访问中心。

### 保留数据卸载或永久清除

移除 Agent 前，先从所有配置和串联脚本解除 Hook 引用，恢复原断线入口并使配置生效。确认 Spool 已消费、待传数据已获中心确认，再设置 `HOOK_DETACHED=yes`。节点永久下线时在「节点」吊销 Token。

按角色选一条命令。`remove` 停用并移除服务，保留配置、数据库、Spool 和账户。另一角色仍安装时，统一命令切换至剩余角色。

```sh
sudo env HOOK_DETACHED=yes apt remove ocservpilot-agent
sudo apt remove ocservpilot-server
```

**永久清除**时，将对应命令中的 `remove` 换成 `purge`。它还会删除该角色的配置和默认数据目录，Agent 还会删除断线 Spool。服务账户保留。自定义路径下的数据库需单独核对。清除后重装 Agent 会产生新世代。

## 诊断与排错

由 root 执行 `doctor server` 或 `doctor agent`。诊断先检查安装文件，再切换到对应服务账户读取配置和已有数据库。Agent 还会用空历史批次验证 TLS、Token、世代和中心时间。诊断不会注册世代、踢出连接、解封或重载服务。

服务启动失败时，在对应主机查看最近 50 行日志。

```sh
sudo journalctl -u ocservpilot-server -n 50 --no-pager
sudo journalctl -u ocservpilot-agent -n 50 --no-pager
```

### 为什么连接字段和 TUN 显示未验证？

没有在线连接时缺少可检查的接口。接入真实客户端，确认 `sudo occtl --json show users` 能列出该连接，再运行 `sudo ocpilot doctor agent`。若仍无法读取计数，核对网络命名空间和对应 TUN 接口的 sysfs 读取权限。

### 只有 auth.log 时如何核对 sudo 静默？

`doctor agent` 会执行 users、status、bans 采集以及两次预期被拒的 sudo 请求，可能触发系统拒绝通知。缺少 journald 或拒绝对照时，自动检查返回非零。若系统仅写入 `/var/log/auth.log`，可按以下步骤人工核对。

1. 管理员记录起止时间。以下命令以服务账户连续采集三次，再测试两次拒绝，逐次打印 sudo PID 和退出码。

   ```bash
   date -Is
   sudo -u ocservpilot bash <<'CHECK'
   probe() {
       sudo -n "$@" <<<users >/dev/null 2>&1 &
       pid=$!
       wait "$pid"
       printf 'pid=%s exit=%s\n' "$pid" "$?"
   }
   for i in 1 2 3; do
       probe /usr/bin/ocpilot-agent privileged collect
   done
   probe /usr/bin/true
   probe -u ocservpilot /usr/bin/true
   CHECK
   date -Is
   ```

2. 前三次退出码应为 0，后两次应为 1。用 `sudo less /var/log/auth.log` 按时间窗口和上述 PID 查找 sudo 记录，排除外层切换账户的日志。
3. 三个采集 PID 应无 `COMMAND=` 成功记录和 `pam_unix(sudo:session)` 开关记录。最后一次同账户拒绝应包含 `command not allowed`、`USER=ocservpilot` 和 `COMMAND=/usr/bin/true`。日志不可读、无法匹配 PID 或缺少拒绝对照时，静默状态仍为未验证。

### 时钟偏差告警怎么处理？

扣除半程网络延迟后，偏差超过 30 秒会告警。分别在中心和节点执行 `timedatectl status`，检查时间同步服务。同步恢复后，在「节点」查看下一次心跳的偏差并复查诊断。

### 更换数据库后为什么需要确认世代？

新库有新的世代标识。先核对节点身份、`database` 路径和备份。误用空库时停服恢复原库。确认是计划内换库后，在「节点」核对当前和待确认的世代，点击「启用新世代」。中心保留旧历史，退休世代停止写入。

### Token 丢失或认证失败怎么办？

核对中心域名、证书链、节点 ID 和代理的 Authorization 透传。Token 丢失时在「节点」轮换，旧值立即失效。可复制弹窗的更新命令，或用 `sudoedit /etc/ocservpilot/agent.json` 手动更新 Token，保持 `root:ocservpilot 0640`，执行 `sudo systemctl restart ocservpilot-agent` 并检查心跳。

### 自定义 ocserv 配置路径

使用自定义主配置时，移除已安装的 Agent 前先解除所有直接和串联引用，使配置生效，再指定实际路径。已 remove 后单独 purge 无需再次确认。

```sh
sudo env OCSERV_CONF=/etc/ocserv/custom.conf HOOK_DETACHED=yes apt remove ocservpilot-agent
```

## 速查表

### CLI

| `ocpilot` 子命令 | 运行身份与用途 |
| --- | --- |
| `server`、`agent` | systemd 以各自服务账户启动 |
| `admin reset-password` | `ocservpilot-server` 交互初始化或重置管理员密码 |
| `doctor server`、`doctor agent` | root 检查本机安装和运行条件 |
| `hook disconnect` | ocserv 断线脚本调用，只写本地 Spool |
| `privileged collect`、`privileged execute` | Agent 通过 `sudo -n` 采集或执行受限操作 |

### 默认安装路径

| 路径 | 属主与组 | 权限 |
| --- | --- | --- |
| `/usr/bin/ocpilot-{server,agent}` | `root:root` | `0755` |
| `/etc/ocservpilot/server.json` | `root:ocservpilot-server` | `0640` |
| `/etc/ocservpilot/agent.json` | `root:ocservpilot` | `0640` |
| `/etc/ocservpilot/disconnect-hook` | `root:root` | `0755` |
| `/var/lib/ocservpilot/server/` | `ocservpilot-server:ocservpilot-server` | `0700` |
| `/var/lib/ocservpilot/agent/` | `ocservpilot:ocservpilot` | `0700` |
| `/var/spool/ocservpilot/disconnect/` | `root:ocservpilot` | `0770` |
| `/etc/sudoers.d/ocservpilot` | `root:root` | `0440` |
| `/usr/lib/systemd/system/ocservpilot-{server,agent}.service` | `root:root` | `0644` |

### 默认周期与阈值

| 项目 | 周期或触发条件 |
| --- | --- |
| 消费断线 Spool | 每 2 秒 |
| 在线采样、心跳领取命令、实时页面刷新 | 每 10 秒 |
| 节点离线 | 距最后一次有效心跳满 30 秒 |
| 上报变更的小时流量和连接日志 | 启动时消费 Spool 后及每 60 秒同步，每批新断线结算提交后主动同步。同步失败后暂停主动触发，暂时性网络故障可由成功心跳提前补传一次，遵守 Retry-After |
| 查询服务状态和封禁列表 | 启动时及之后每 60 秒一次 |
| 异常结算 | 连续至少 3 次有效采样找不到连接，且自首次发现消失已满 60 秒。采样失败不算消失 |
| 命令过期 | 从中心创建起 60 秒，包含传输和排队时间 |
| 清理过期数据 | 每日一次 |

### 数据保留

流量按 UTC 小时汇总，查询范围向外取整到完整小时。连接日志查询保留分钟精度。迟到的断线事件只补记正差额，计入事件发生的小时。

| 数据 | 保留规则 |
| --- | --- |
| 双端小时流量 | 永久保留，同步确认后仅更新进度 |
| 中心在线状态 | 仅保留最新快照 |
| 中心连接日志 | 自断线起 30 天，过期补传经确认后丢弃 |
| 中心命令记录 | 90 天 |
| Agent 连接日志 | 对应版本获中心确认后清理 |
| Agent 命令记录 | 去重至少 24 小时，未确认结果继续保留 |
| Agent 待传统计、日志和结果 | 持续保留至中心确认 |
| 断线 Spool | 成功入库后删除，重复事件按事件 ID 去重 |
