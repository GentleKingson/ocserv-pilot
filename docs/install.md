# 一键安装

[返回部署手册](deploy.md)

先[准备主机](../README.md#准备主机)。中心已运行？直接[接入节点](#从控制台接入节点)。

## 安装中心

在中心主机的交互终端运行以下**任意一条**命令。使用 Caddy 时，先确认域名已指向本机，TCP 80 和 443 可用。

### 使用交互菜单

运行命令后，选择 `1) 安装 Server`：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash
```

### 自动配置 Caddy

把 `pilot.example.com` 换成你的域名，不带协议或端口：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --domain pilot.example.com
```

### 使用已有的反向代理

`--skip-caddy` 让脚本跳过代理检查和配置。安装后，请[将 HTTPS 请求转发到中心](server.md#配置-https-反向代理)。

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- server --skip-caddy
```

## 设置管理员密码并登录

脚本默认下载最新正式版，核对安装包的校验和、角色、版本和架构后，交给 APT 安装。要安装指定版本，在 `server` 后加 `--version X.Y.Z`。

按提示回车，等终端提示设置密码时，再输入两次管理员密码。这一步需要 `runuser` 和交互终端（`/dev/tty`）。服务启动后，打开中心的 HTTPS 地址并登录。若安装中断，请[用相同版本继续安装](#重复执行安装命令)。

## 从控制台接入节点

> [!WARNING]
> 命令含只显示一次的 Token。它通过标准输入传给 `sudo bash`，但剪贴板、Shell 历史和录屏仍可能留存明文。只在可信终端执行，关闭命令跟踪。敏感环境请[手动填写配置](node.md)，不要把 Token 写进进程参数。

1. 用节点能访问的 HTTPS 地址登录中心，打开「节点」，点击「添加节点」。
2. 复制完整命令。先核对中心地址、节点 ID 和[断线 Hook 的配置路径](#一键安装时的断线-hook)，再到对应的 ocserv 主机执行。若弹窗没有命令，请[手动接入](node.md)。
3. 脚本检查 occtl，写入配置（`root:ocservpilot 0640`），处理 Hook 并启动服务。回到「节点」查看首次心跳，再[验证一条真实连接](node.md#启动并验证)。

**命令会安装哪个版本？** 添加节点时，正式版中心查询最新正式版，候选版中心从最近 100 条 GitHub 发布记录中选发布时间最新的 RC。查询失败或超过 3 秒时，弹窗提示改用中心版本。命令中的脚本标签和 `--version` 固定为选中的版本。

**轮换 Token 会升级 Agent 吗？** 不会。轮换命令使用中心版本。两端版本不同时，把脚本标签和 `--version` 一起改为节点已安装的版本，或[手动更新 Token](troubleshooting.md#token-丢失或认证失败怎么办)。源码构建未设置 `server.releaseVersion` 时，请手动接入；[打包脚本](../deploy/package.sh)会写入该版本号。

## 一键安装时的断线 Hook

脚本默认读取 `/etc/ocserv/ocserv.conf`，不会查找 ocserv 的启动参数。使用其他主配置时，把命令末尾的 `sudo bash` 换成 `sudo OCSERV_CONF=/实际路径/ocserv.conf bash`。文件和父目录应由 root 控制。

| 主配置 | 脚本如何处理 |
| --- | --- |
| 没有 Hook 或附加配置 | 同目录备份为 `.bak.随机后缀`，在副本追加 Hook。通过 `ocserv --test-config` 后替换原文件，执行 `occtl reload` |
| 只有项目 Hook，且与模板一致 | 跳过，不重复添加 |
| 有第三方 Hook、附加配置，或路径、权限无效 | 保留原文件，继续启动 Agent。请[手动核对或串联](node.md#配置断线-hook) |

检查失败时原文件不变。重载失败时脚本恢复备份；若期间有人修改配置，脚本会停止，避免覆盖改动。脚本不会重启 VPN。

## 重复执行安装命令

| 执行情形 | 处理方式 |
| --- | --- |
| 首次安装中断，版本相同 | 若尚未创建管理员，继续设置密码；若 Agent 配置仍是原始模板，继续填写配置 |
| 已安装相同版本，未轮换 Token | 保留配置、密码、Token、Hook 和服务状态。中心按本次选项处理 Caddy |
| 轮换 Token | 核对中心和节点后，只更新 Token 并重启 Agent，保留数据库。尚未安装时按首次安装处理 |
| 中心地址或节点 ID 不符 | 拒绝覆盖 |
| 已装其他版本或残留数据 | 停止，按[升级与卸载](deploy.md#升级与卸载)手动处理 |

首次安装时，脚本用 `/etc/ocservpilot/.<角色>-installing` 标记安装进度，服务启动成功后删除该目录。

在控制台轮换 Token 后，旧值立即失效。请使用新命令，其中的 `--token` 已换成 `--update-token`。

## 脚本会改动哪些 Caddy 配置？

`--domain` 添加一个站点，转发到中心监听地址（默认 `127.0.0.1:8080`）。已有 Caddy 不升级，保留证书和站点。未安装时从 APT 安装；源中缺包时先手动安装再重跑。

`caddy.service` 启动和重载时，`--config` 必须指向同一普通 Caddyfile。使用 API、JSON 或符号链接时，改用 `--skip-caddy`，不要同时传 `--domain`。

脚本检查同名站点（含 `import`），遇到冲突就停止。首次修改前在原目录备份为 `.ocservpilot-backup.*`，校验副本后才替换并启动或重载。失败时恢复备份，若有人同时编辑则保留现场。备份可能含凭据。

已装中心可用 `--domain` 补配，默认沿用已装版本，不重复添加相同站点。换域名或监听地址需手动修改。用 `sudo journalctl -u caddy -b` 查看证书签发情况。

## 在哪里看安装日志？

安装失败时按提示查看 `/var/log/ocservpilot-<角色>-install.*`（摘要、APT、dpkg、needrestart）或 `/var/log/caddy-install.*`。前者仅 root 可读，不含密码交互和 Agent 配置。分享前仍需移除软件源凭据。

进度走标准错误，结果走标准输出。重定向或设置 `NO_COLOR=1` 后使用纯文本。Agent 可无终端安装。

## 安装候选版

默认安装只跟随 GitHub 的最新正式版。真机验收时显式指定已发布的 RC，脚本和安装包使用同一个标签。例如：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/v0.1.2-rc.8/install.sh | sudo bash -s -- server --version 0.1.2-rc.8 --domain pilot.example.com
```

`--version` 接受可选的 `v` 前缀。RC 编号从 1 开始，不带前导零。验收特定 RC 时，确认 Agent 命令中的脚本标签和 `--version` 都指向该 RC。中断后重跑时保留版本参数。维护者按[候选版发布与真机验收](../tests/acceptance/README.md#候选版发布与真机验收)确认正式发布。
