# OcservPilot 部署手册

首次部署可用[一键安装](#一键安装)。手动部署按[准备发布包](#准备发布包) → [部署中心](#部署中心) → [接入节点](#接入节点)操作。已有实例可直接查看[升级与卸载](#升级与卸载)、[诊断与排错](#诊断与排错)或[速查表](#速查表)。

## 一键安装

先核对[平台和主机条件](#准备发布包)。两端需要 curl，自动配置 Caddy 和接入 Agent 时使用 Python 3 标准库读写 JSON。下列命令任选一条，在带终端的中心主机执行。直接指定 Server 可跳过菜单，首次初始化时按提示回车，再等密码提示出现后输入两次管理员密码。脚本从 `/dev/tty` 读取输入。

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --skip-caddy
```

默认取最新稳定 Release，在 `server` 后追加 `--version X.Y.Z` 可指定已发布版本。脚本按 dpkg 架构下载 DEB，核对该版本的 SHA256SUMS、角色、版本和架构，再交给 apt 安装。Server 首装以服务账户初始化管理员，启用并启动服务。默认由 Caddy 转发到 Server 的实际回环地址（默认 `127.0.0.1:8080`）。若密码输入失败或安装在 DEB 配置完成后中断，用相同版本重跑原命令。脚本通过 `runuser` 让服务账户直接读写终端。已有数据库时用 `doctor server` 检查管理员，已设置的密码会保留。

交互菜单默认启用 Caddy。将 `pilot.example.com` 换成解析到本机的域名，确保 TCP 80、443 可用。仅指定 `server` 时会提示输入域名。`--domain` 只接受域名，与 `--skip-caddy` 互斥。选择否或跳过时，脚本不检查、安装或修改任何代理，请自行[配置 HTTPS](#配置-https-反向代理)。独立安装 Server DEB 也需自行配置代理。

- 未检测到 Caddy 时用系统 APT 源安装，日志在 `/var/log/caddy-install.*`。源中没有该包时，先按 Caddy 官方说明安装，再重跑。已有 Caddy 不重装、不升级，保留证书和已有站点。
- 自动配置要求 `caddy.service` 的启动与重载命令通过 `--config` 指向同一普通 Caddyfile。脚本检查包含 import 的站点，遇到同域名冲突时停止。使用 API、JSON、符号链接或其他无法识别的服务布局时，请跳过并手动配置。
- 首次添加站点前，在配置同目录备份为 `.ocservpilot-backup.*`。脚本在副本末尾追加站点，校验通过才替换并重载，未运行的服务会启用并启动。启动或重载失败时，脚本会还原文件；若检测到期间有人修改了配置，则保留现场并提示核对备份。备份可能含凭据，请妥善保管。
- 已有 Server 可直接运行上面的 `--domain` 命令补配，未指定版本时沿用已安装版本。失败后修复原因再重跑，相同站点不会重复追加。更换域名或监听地址请手动修改已有站点。配置成功后用 `journalctl -u caddy -b` 检查证书签发，再访问输出的 HTTPS 地址。

安装进度写入标准错误，结果写入标准输出。重定向的输出使用纯文本，终端下可设置 `NO_COLOR=1` 关闭颜色。Agent 可无终端执行，Server 首次设置密码仍需交互终端。

安装新包时，脚本将摘要校验结果和 APT、dpkg、needrestart 输出写入 `/var/log/ocservpilot-<角色>-install.XXXXXX`（随机后缀，root 所有，权限 `0600`）。密码交互和 Agent 配置不写入该日志。APT 失败时按提示查看对应日志，分享前请去除软件源凭据等敏感信息。

### 安装候选版

默认安装只跟随 GitHub 的最新正式版。真机验收时显式指定已发布的 RC，脚本和安装包使用同一个标签。例如：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/v0.1.2-rc.1/install.sh | sudo bash -s -- server --version 0.1.2-rc.1 --domain pilot.example.com
```

`--version` 接受可选的 `v` 前缀。RC 编号从 1 开始，不带前导零。验收特定 RC 时，确认 Agent 命令中的脚本标签和 `--version` 都指向该 RC。中断后重跑时保留版本参数。维护者按[候选版发布与真机验收](../tests/acceptance/README.md#候选版发布与真机验收)确认正式发布。

### 从控制台接入节点

1. 用节点可访问的 HTTPS 地址打开中心。在「节点」添加节点，复制弹窗中的整条命令，到已启用 occtl 的 ocserv 主机执行。交互菜单的 Agent 选项也会指向这里。
2. 添加节点时，中心查询 GitHub Releases。正式版选最新稳定版，RC 版从最近 100 条发布记录中选发布时间最新的 RC。查询失败或超过 3 秒时，弹窗提示改用中心版本。命令使用当前 HTTPS 源地址、节点 ID 和 `--token`，脚本标签与 `--version` 固定为生成时选中的版本。使用 v0.1.0 或无发布版本的开发构建时请[手动接入](#接入节点)。
3. Agent 首装检查 occtl，写入 `root:ocservpilot 0640` 的配置，处理断线 Hook，启用并启动服务。脚本检查 systemd 状态。到「节点」查看首次心跳确认上线，按[启动并验证](#启动并验证)检查真实连接和断线入账。

轮换 Token 仍使用中心版本，不查询最新发布，也不会自动升级已有 Agent。若节点已安装其他版本，请将轮换命令中的脚本标签和 `--version` 一起改为节点已安装的版本。Box 从源码构建时，在部署分支的 `.amp/box.yaml` 中将 `server.releaseVersion` 设为已发布版本（不带 `v`），用于选择首装渠道、查询失败时回退和轮换 Token。

**保护凭据**。Token 和命令只在签发或轮换时显示。复制命令通过标准输入向 sudo Bash 传递参数，避免在 sudo 参数中记录 Token。剪贴板、Shell 历史、终端录屏或输入审计仍可能留存明文。仅在可信终端执行，关闭命令跟踪，避免粘贴到工单、日志或聊天。直接以命令行参数调用脚本还会暴露进程参数，敏感环境建议手动编辑配置。

| 执行情形 | 处理方式 |
| --- | --- |
| 首装中断后同版本重跑 | 继续初始化缺失的管理员或填写仍为原始模板的 Agent 配置。脚本在服务启动成功后清除 `/etc/ocservpilot/.<角色>-installing` 目录 |
| 已完成安装的同版本 Server 或同中心、同节点的 Agent 普通重跑 | 保留双端配置、密码、Token、Hook 和双端服务状态，Server 按本次选项处理 Caddy |
| 控制台轮换 Token | 旧值立即失效。复制新命令执行，`--update-token 新值` 单独使用，校验中心和节点后只更新 Token 并重启 Agent，保留数据库和世代。未安装时按首装流程执行 |
| 中心地址或节点 ID 不符 | 拒绝覆盖 |
| 已装其他版本或残留数据 | 停止，按[升级与卸载](#升级与卸载)手动处理 |

### 一键安装时的断线 Hook

首装默认使用 `/etc/ocserv/ocserv.conf`，不探测运行中的 ocserv 启动参数。若 ocserv 使用其他主配置，安装前请将复制命令中的 `sudo bash` 改为 `sudo OCSERV_CONF=/实际路径/ocserv.conf bash`，以免改动未使用的默认配置。请确认该文件和父目录由 root 控制。

- 无 Hook 时在同目录创建 `.bak.随机后缀` 备份，在临时副本追加项目 Hook。通过 `ocserv --test-config` 后替换原文件并执行 `occtl reload`。检查失败保留原文件，重载失败恢复备份并报错。替换或恢复前若检测到配置内容变化，脚本会停止并保留现场。修复后按[手动步骤](#配置断线-hook)完成接入及启动，脚本不会重启 VPN。
- 已有项目 Hook 时跳过。发现第三方 Hook、附加配置或配置路径或权限无效时，保留现场并继续启动 Agent，请[人工核对或串联](#配置断线-hook)。心跳上线后仍需验证断线事件。

## 准备发布包

| 主机 | 准备工作 |
| --- | --- |
| 构建机 | 仅源码打包需要 Go 1.26.0 或更高版本、sh、dpkg-deb |
| 两端目标机 | Linux amd64 或 arm64，Debian 12/13 或 Ubuntu 22.04/24.04，systemd、Bash、sudo、系统 CA |
| 中心 | 指向本机的域名，Caddy 或 Nginx 提供 HTTPS |
| 节点 | 原生安装并运行 ocserv，启用 `use-occtl` 和默认控制套接字，能通过 HTTPS 访问中心 |

从 [GitHub Releases](https://github.com/GentleKingson/ocserv-pilot/releases) 下载对应角色、架构的 DEB 和同一版本的 `SHA256SUMS`。在空目录中核对来源和摘要，确认每个要安装的文件均显示 OK。以下以 0.1.1 为例。

```sh
dpkg --print-architecture
sha256sum --check --ignore-missing SHA256SUMS
```

候选版可用 `sh deploy/package.sh 0.1.2-rc.1` 打包。文件名保留发布版本，例如 `ocservpilot-server_0.1.2-rc.1_amd64.deb`。用 `dpkg-deb -f 文件名 Version` 查到的包版本是 `0.1.2~rc.1`，dpkg 排序为 `0.1.1 < 0.1.2~rc.1 < 0.1.2~rc.2 < 0.1.2`。[从控制台升级 Agent](#从控制台升级-agent) 也遵循此顺序。

正式版源码打包运行 `sh deploy/package.sh 0.1.1`，在 `dist/` 生成四个 DEB 和摘要。只构建本机架构可在版本后追加 `"$(dpkg --print-architecture)"`。仅支持全新部署或 DEB 升级，不接管旧脚本安装。单独安装 DEB 时创建配置，不自动启用或启动服务。Agent 依赖 sudo 和系统 CA，ocserv 由管理员自行安装。

## 许可证与对应源码

本源码树采用 [AGPL-3.0-only](../LICENSE)。此前按 Apache-2.0 发布的版本（含 v0.1.2）仍适用原许可。两个 DEB 的 `/usr/share/doc/ocservpilot-角色/copyright` 列出源码地址，同目录附带[第三方声明](../THIRD_PARTY_NOTICES.md)和许可全文。

在同一 Release 下载 `ocservpilot-版本-source.tar.gz` 和同名 `.sha256`，用 `sha256sum -c 文件名.sha256` 校验后解压。该包包含构建和安装脚本、前端资源及 `vendor/` 下的 Go 依赖。进入解压目录，用对应版本运行 `sh deploy/package.sh 版本` 即可重新打包。`SHA256SUMS` 仍只覆盖 DEB。

分发修改版时保留许可与版权声明，显著标明修改及日期。通过网络分发二进制时，在下载处一并提供对应源码，不另收费。通过网络运行修改版时，向所有远程交互用户显著提供免费获取该版本对应源码的入口。源码应包含实际修改、依赖和必要脚本，不要包含线上数据库、密码或 Token。

自建发行版请在打包时设置 `SOURCE_URL` 为用户可访问的完整源码下载地址，否则脚本按官方 Release 地址生成链接。该地址只写入 DEB 的 `copyright` 文件。修改版运营者需另行向远程交互用户显著提供源码下载入口，不能只在安装包内注明地址。

## 部署中心

### 安装和初始化管理员

```sh
sudo apt install ./ocservpilot-server_0.1.1_$(dpkg --print-architecture).deb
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

按提示输入两次管理员密码，终端会隐藏输入。登录时只需密码。登录后，在控制台右上角点击「管理员」进入「修改密码」页面，输入当前密码和两次新密码（最多 72 字节）。忘记密码时可再次执行以上命令重置。两种方式都会撤销所有设备的登录会话。

### 配置 HTTPS 反向代理

一键安装已配置 Caddy 时跳过本节。手动部署时在中心主机任选一套配置，将 `pilot.example.com` 换成实际域名。浏览器和 Agent 共用该域名，所有路径原样转发。两套配置均放行最大 4 MiB 的请求体。若前面还有网关，也要放行至少 4 MiB，关闭缓存，并从日志中排除 Authorization、Cookie 和 Set-Cookie。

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
sudo apt install ./ocservpilot-agent_0.1.1_$(dpkg --print-architecture).deb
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

预期为 `root:ocservpilot 640`（权限 `0640`）。免密授权仅含固定的 `privileged collect`、`privileged execute` 和 `privileged upgrade`。保留随包提供的 systemd 和 sudoers 设置，Agent 需要调用 sudo 并读取宿主机 TUN 计数。系统日志由管理员检查。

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

确认服务为 `active`。在「节点」等到首次心跳，中心会把该节点与本地数据库的标识（世代）绑定。此时即可运行诊断，无需在线客户端。

新库首次启用时，Agent 对首份完整快照中在启用前或同秒开始的连接只记录基线，后续只计增量。完整快照后才出现的同秒新连接从零计量。仅有断线通知且起止时间都落在启用同一秒时，无法区分已有流量，保留「数据不完整」审计。同库重启沿用原计量起点和首次完整快照时间。

```sh
sudo ocpilot doctor agent
```

若需验证实际流量，接入测试客户端，在「活跃连接」确认该连接和上下行计数。断开测试客户端后，Hook 将事件写入 Spool，Agent 入库后删除事件文件。等下一轮历史同步，在「连接日志」核对断线时间、最终计数和差额。

## 升级与卸载

### 从控制台升级 Agent

先按下节升级 Server。控制台只把 Agent 升到 Server 当前版本，允许在 RC 和正式版之间跨版本向上升级，不允许同版重装或降级。例如 `0.1.2` 可以升到 `0.1.3-rc.1`，不能回到 `0.1.2-rc.1`。升级期间 Agent 暂停采集，ocserv 照常运行。

1. 打开「节点」，点击 Agent 版本号旁的「升级」。桌面端展开节点详情后，按钮在右侧详情栏。核对节点名和新旧版本，点击「确认升级」。节点须在 60 秒内开始升级，无需在 60 秒内完成。
2. 在「运维 → 操作记录」查看结果。中心收到安装成功的回报和新版 Agent 的心跳后，才会显示成功。
3. 检查节点世代、流量和补传进度，确认正常后再升级下一台。

**没有升级按钮？** 先检查节点是否在线、Agent 版本是否低于 Server。旧版 Agent 若不支持远程升级，需先手动安装一次新版 DEB。自定义数据库路径和开发构建请按下节手动操作。

**旧 Agent 拒绝 RC 目标？** 只支持升级到正式版的旧 Agent 也可能显示升级按钮。首次升级到 RC 时，请手动安装新版 DEB，或先通过控制台升到支持 RC 目标的正式版。

节点需能通过 HTTPS 访问 `api.github.com`、`github.com` 和 `release-assets.githubusercontent.com`。升级程序只接受 `GentleKingson/ocserv-pilot` 对应标签的不可变发布，RC 必须标记为预发布，正式版必须未标记为预发布。程序按 `SHA256SUMS` 校验安装包，并核对包名、版本和架构。查询失败、遇到限流或发布仍可修改时，Agent 会继续运行。校验依赖 GitHub 和仓库发布者，不使用独立签名。

校验通过后，systemd 临时服务停止 Agent，备份配置、数据目录和断线 Spool，再用 dpkg 安装新包并启动 Agent。

**维护者**：发布前在仓库启用 [不可变发布](https://docs.github.com/en/code-security/supply-chain-security/understanding-your-software-supply-chain/immutable-releases)，发布后用 `gh api repos/GentleKingson/ocserv-pilot/releases/tags/vX.Y.Z --jq .immutable` 确认返回 `true`。旧的可变发布不能用作远程升级目标。

**失败处理**：已下发任务在创建 15 分钟后仍未确认会显示「状态未知」。不要直接重复操作。用 `sudo journalctl -u ocservpilot-agent-upgrade -u ocservpilot-agent -b`、`sudo dpkg --audit` 和 `sudo ocpilot doctor agent` 核对安装状态。备份或安装失败时，若包仍完整配置，升级程序会尝试恢复服务；包未配置完成时需手动修复。程序不会自动回滚数据库，恢复时注意保留新增的断线事件。

备份位于 `/var/backups/ocservpilot-agent.*/agent.tar`，包含 Token 和连接数据，仅限 root 访问。升级前预留空间，确认运行正常后由管理员清理；卸载和清除软件包不会删除这些备份。

### 先升级 Server，再升级 Agent

以下以 v0.1.0 升级到 v0.1.1 为例。旧中心会拒绝新 Agent 上报的未知字段。升级前记录节点世代、小时流量和待传进度。从 Releases 下载并校验新版包。普通 `apt upgrade` 无法发现 Releases 上的新版本。服务运行中会拒绝升级或同版重装。停服后安装保留配置和开机自启状态，需手动启动。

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

**一键卸载 Agent**：在节点运行安装菜单选择「3) 卸载 Agent」，或按需选一条命令。需要 Python 3，无需重新提供 Token 或下载 DEB。

```sh
# 默认保留配置、Token、数据库、断线队列和服务账户
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent
# 永久清除，须在终端输入 PURGE；也适用于已 remove 的节点
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent --purge
```

已有脚本可执行 `sudo bash install.sh uninstall agent`，永久清除追加 `--purge`。脚本只卸载 Agent，不重启 VPN，不移除同机 Server，也不删除中心历史。停止采集后不再记录后续流量。普通卸载后要沿用原世代，请手动装回相同版本的 DEB，恢复 Hook 并启用、启动服务。永久清除后重装会产生新世代，需在中心确认。永久下线时请在「节点」吊销 Token。

- 脚本按安装记录定位主配置，旧版默认 `/etc/ocserv/ocserv.conf`。使用其他路径时在 `sudo` 和 `bash` 之间加 `OCSERV_CONF=/实际路径/ocserv.conf`。只自动删除唯一且与安装模板完全一致的 Hook 行，校验后原子替换并执行 `occtl reload`。检测到第三方脚本、附加配置或无法确认引用时，先手动解除所有项目引用、恢复原入口并使配置生效，再加 `HOOK_DETACHED=yes` 重跑。若并发编辑或重载失败，请核对现场提示。
- 永久清除前检查断线队列、待传小时流量、审计和命令结果。服务运行时每轮最多等待约 75 秒，停服后再检查。仍有积压或检查失败时拒绝清除，请恢复同步再试。已卸载的节点需要先手动装回 DEB 补传。
- 永久清除删除 `agent.json`、默认 Agent 数据目录和断线队列。新安装在 `/etc/ocservpilot/` 下用 `.agent-install.json` 记录主配置路径、日志及备份的路径和摘要，用 `.agent-account` 标记 DEB 新建的账户和组。只清理记录匹配的文件和未另作他用的专属账户。复用的账户、旧版无记录或已更改的备份和日志、自定义数据库留给管理员核对。请勿在默认 Agent 数据目录混放其他文件。
- 若提示「服务账户或组未完全清理」，请按前面的提示核对 `ocservpilot` 账户、组及文件归属。即使文件属于 root，只要组是 `ocservpilot`，脚本也会保留账户和组，例如 sudo 拒绝请求后留下的 `/run/sudo/ts/` 时间戳。永久清除会移除账户归属记录，重跑不会自动补删账户。确认没有其他用途后再手动处理。

**手动使用 APT**：移除 Agent 前，先从所有配置和串联脚本解除 Hook 引用，恢复原断线入口并使配置生效。确认 Spool 已消费、待传数据已获中心确认，再设置 `HOOK_DETACHED=yes`。直接运行 APT 不会执行一键脚本的同步检查和额外清理。

按角色选一条命令。`remove` 停用并移除服务，保留配置、数据库、Spool 和账户。另一角色仍安装时，统一命令切换至剩余角色。

```sh
sudo env HOOK_DETACHED=yes apt remove ocservpilot-agent
sudo apt remove ocservpilot-server
```

**永久清除**时，将对应命令中的 `remove` 换成 `purge`。它还会删除该角色的配置和默认数据目录，Agent 还会删除断线 Spool。服务账户保留。自定义路径下的数据库需单独核对。清除后重装 Agent 会产生新世代。

## 诊断与排错

由 root 执行 `doctor server` 或 `doctor agent`。诊断检查安装路径、属主和权限，再切换到服务账户读取配置，以只读方式打开已有数据库。中心检查管理员是否已初始化。节点检查 sudoers 语法、采集和执行授权、Spool 访问权限，用空历史批次验证 TLS、Token、世代及中心时间，并采集一次 users。可重复运行，不注册世代、不刷新心跳、不领取命令。

总时限为 20 秒。仅有 `[通过]`、`[告警]` 或 `[跳过]` 时退出码为 0。检查失败或超时显示 `[失败]`，退出码为 1。

服务启动失败时，在对应主机查看最近 50 行日志。

```sh
sudo journalctl -u ocservpilot-server -n 50 --no-pager
sudo journalctl -u ocservpilot-agent -n 50 --no-pager
```

### 为什么跳过 TUN 检查？

users 采集成功但没有在线连接时，诊断跳过 TUN 检查。接入真实客户端，确认 `sudo occtl --json show users` 能列出该连接，再运行 `sudo ocpilot doctor agent`。若仍无法读取计数，核对网络命名空间和对应 TUN 接口的 sysfs 读取权限。

### 如何验证安装模板和 sudo 日志静默？

日常诊断不依赖 journald，也不主动触发 sudo 拒绝。候选版本的模板一致性、三项采集、拒绝对照和 PAM 日志静默由[隔离验收](../tests/acceptance/README.md#隔离验收范围)验证。现场修改过 sudoers 或 Hook 时，请另行核对其内容。

### 时钟偏差告警怎么处理？

扣除半程网络延迟后，偏差超过 30 秒会告警。分别在中心和节点执行 `timedatectl status`，检查时间同步服务。同步恢复后，在「节点」查看下一次心跳的偏差并复查诊断。

### 更换数据库后为什么需要确认世代？

新库有新的世代标识。先核对节点身份、`database` 路径和备份。误用空库时停服恢复原库。确认是计划内换库后，在「节点」点击节点名称展开详情，核对当前和待确认的数据库 ID，点击「确认新数据库 ID」。中心保留旧历史，退休世代停止写入。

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
| `privileged upgrade` | Agent 通过 `sudo -n` 启动固定的临时升级服务，不授权任意 systemd 命令 |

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

### 节点和连接诊断

控制台只展示 IPv4 连接地址。节点封禁数来自 `occtl --json show ip bans` 的 IPv4 列表，解封仅接受该列表中的 IPv4 地址。列表缺失、过期或含无效记录时，封禁数显示为 `—`；有效列表没有 IPv4 地址时显示为 0。

在「节点」选择节点，查看 ocserv 启动时间、运行时长、本次启动以来的认证失败次数和封禁 IP 数。中心仅在同一次启动的连续有效样本间计算失败增量。离线、采样间隔满 90 秒或计数回退时不显示增量。心跳正常但服务状态满 90 秒未更新时，页面标记旧数据；检测到重启后提示 10 分钟。

在「活跃连接」点击「详情」查看该次采样的客户端、隧道、加密、压缩和限速信息。打开时暂停列表刷新，关闭后重新获取。旧 Agent 或心跳超过 4 MiB 时可能只显示基础信息。缺失字段显示为 `—`，不表示零或未启用。诊断信息只保存在中心内存中，不参与流量入账。

### 默认周期与阈值

| 项目 | 周期或触发条件 |
| --- | --- |
| 消费断线 Spool | 每 2 秒 |
| 在线采样、心跳领取命令、实时页面刷新 | 每 10 秒 |
| 总览实时速率 | Server 每 10 秒汇总一次新收到的有效连接速率，内存保留最近 10 分钟，重启后重新积累。空心点表示部分数据，缺测留空，正常采集且无人在线记为零。曲线显示采样间隔内的平均速率，不用于累计流量核算 |
| 节点离线 | 距最后一次有效心跳满 30 秒 |
| 上报变更的小时流量和连接日志 | 启动时消费 Spool 后立即同步，此后每 60 秒同步一次。断线结算入库后等下一轮上报。失败后保留待传数据，按周期重试，跳过 Retry-After 指定期限内的轮次 |
| 查询服务状态和封禁列表 | 启动时及之后每 60 秒一次。执行含解封操作的命令批次后，额外采集一次封禁列表。重复提交或列表已更新时，刷新页面核对目标 |
| 异常结算 | 连续至少 3 次有效采样找不到连接，且自首次发现消失已满 60 秒。采样失败不算消失 |
| 命令过期 | 从中心创建起 60 秒，包含传输和排队时间 |
| 清理过期数据 | 每日一次 |

### 数据保留

控制台按十进制显示流量和速率：1 MB = 1,000,000 字节，1 GB = 1,000 MB，1 MB/s 表示每秒 1,000,000 字节。数据库仍以字节为单位保存流量。

底层按 UTC 整点小时汇总流量，控制台默认跟随浏览器时区（通过 `__Host-tz` Cookie，缺省回退 UTC）展示时间并按当地自然日/月归并统计，查询范围向外取整到完整小时。非整点偏移时区（如 UTC+5:30）的日/月切界存在 30/45 分钟桶对齐偏移。连接日志查询保留分钟精度。迟到的断线事件只补记正差额，计入事件发生的小时。

| 数据 | 保留规则 |
| --- | --- |
| 双端小时流量 | 永久保留，同步确认后仅更新进度 |
| 中心在线状态 | 仅保留最新快照 |
| 中心连接日志 | 自断线起 30 天，过期补传经确认后丢弃 |
| 中心命令记录 | 90 天 |
| Agent 连接日志 | 对应版本获中心确认后清理 |
| Agent 命令记录 | 去重至少 24 小时，未确认结果继续保留 |
| Agent 待传统计、日志和结果 | 持续保留至中心确认 |
| 断线 Spool | 按事件 ID 去重，事务提交后删除。无效文件原地追加 `.bad` 后缀，留待人工检查。读取、入库、删除或隔离失败时保留原文件，下轮重试 |
