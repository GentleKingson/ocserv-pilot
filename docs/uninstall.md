[部署手册](deploy.md) / 卸载与清除数据

# 卸载与清除数据

节点主机可通过一键脚本（或在交互菜单选择 `3) 卸载 Agent`）卸载和清除 Agent。脚本需要 `python3`，无需提供节点 Token 或安装包，不重启宿主机 `ocserv`，也不影响同机运行的 Server 及中心保存的历史记录。

若授予过 [Tuner 权限](install.md#诊断与预览性能调优)，卸载 Agent 即移除该许可与对应 sudoers 规则。即使选择 `--purge`，也保留独立安装的 Tuner、事务数据、恢复单元和 ocserv 启动保护。

卸载中心（Server）或不使用脚本时，按[使用 RPM 卸载](#使用-rpm-卸载)或[使用 APT 卸载](#使用-apt-卸载)操作。

## 卸载 Agent（保留数据）

此操作移除 Agent 服务、程序与 `/etc/sudoers.d/ocservpilot`，自动清理主配置中唯一匹配模板的断线 Hook 并执行 `occtl reload`；同时保留 `/etc/ocservpilot/agent.json`（含 Token）、数据库、断线队列和 `ocservpilot` 服务账户。卸载后节点停止采集。

在节点主机执行：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent
```

输出 `[完成] Agent 已卸载` 后操作完成。后续如需沿用原世代恢复采集，手动安装同版本 Agent 包、恢复断线 Hook 并启动服务即可。

## 永久清除 Agent 数据

> [!WARNING]
> `--purge` 会删除 `/etc/ocservpilot/agent.json`、默认数据目录 `/var/lib/ocservpilot/agent/`、断线队列 `/var/spool/ocservpilot/disconnect/`，以及安装记录匹配的备份、安装日志和新建的专属 `ocservpilot` 账户。执行前请先备份并确认待传数据已同步至中心。

在节点主机的交互终端执行（已保留数据卸载的节点也可直接运行）：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent --purge
```

按终端提示输入 `PURGE` 确认，输出 `[完成] Agent 已清除`（或提示账户需人工核对）表示清理结束。永久下线时，随后到控制台「节点」页吊销其 Token；日后重装将产生新的数据库 ID。

## 卸载安全检查

### 断线 Hook 核验

通过[空机接入](install.md#新主机先接入-agent)的节点若还没有主配置，脚本会核对接入标记、安装记录，并重新检查主机。仅在确认仍为空机时跳过 Hook 处理。

若已授权本机首装，先等 `ocservpilot-ocserv-install` 结束。卸载会将 `ready` 和 `failed` 许可标为 `revoked`，撤下 `/etc/sudoers.d/ocservpilot-install`，保留原任务 ID、失败原因和已完成的安装回执。重新装回 Agent 后，控制台不再提供首装入口。`--purge` 才删除 `/etc/ocservpilot/ocserv-install.json`。两种操作均保留 `ocserv` 包、证书和 VPN 账号。

若已授权首次配置，卸载也会撤下 `/etc/sudoers.d/ocservpilot-configure`，撤销未使用的许可和预览，保留已消费的回执。`--purge` 才删除 `/etc/ocservpilot/ocserv-configure.json`。两种操作都不会把主配置恢复为原厂模板，不删除 `/etc/ocserv/.ocpilot-before-*` 备份，也不取消 `ocserv` 自启。

脚本按 `/etc/ocservpilot/.agent-install.json` 记录的路径查找主配置（无记录时默认 `/etc/ocserv/ocserv.conf`，其他路径可在 `sudo` 后附加 `OCSERV_CONF=/实际路径/ocserv.conf`）。仅当主配置只含唯一一行与项目模板完全一致的 Hook 时才自动剔除，并经 `ocserv --test-config` 校验后原子替换、调用 `occtl reload`。

若存在第三方脚本、`include` 附加配置或分段配置，脚本会停止执行；请先手动解除所有引用并重载 `ocserv`，再附加 `HOOK_DETACHED=yes` 重跑。

### 未同步数据拦截

执行 `--purge` 时，脚本切换到 `ocservpilot` 只读检查断线队列、未确认小时流量、待传连接日志和未确认命令结果。Agent 运行期间最多等待 75 秒完成上报，停服后再次复核；仍有积压或读取失败时拒绝清除（已卸载节点需先装回软件包启动补传）。

### 文件与账户归属核对

脚本只删除 SHA-256 摘要与 `.agent-install.json` 一致的备份和安装日志；自定义路径下的数据库一律保留。仅当 `ocservpilot` 账户匹配 `.agent-account` 快照且全盘不存在归属该用户或组的文件（含 `/run/sudo/ts/` 时间戳）时才删除账户与组；若提示「服务账户或组未完全清理」，由于安装记录已删除，重跑不会补删，确认无其他用途后手动清理即可。

## 使用 RPM 卸载

EL 上优先用前述脚本卸载 Agent。手动卸载不检查待传数据，须先解除所有 Hook 引用、执行 `occtl reload` 并确认已生效，在节点主机运行：

```sh
sudo env HOOK_DETACHED=yes rpm -e ocservpilot-agent
```

Agent 服务、程序和授权移除后数据仍在。需永久清除时仍可用 `uninstall agent --purge`。非默认主配置请同时传 `OCSERV_CONF=/实际路径/ocserv.conf`。

仅卸载中心时，在中心主机运行：

```sh
sudo rpm -e ocservpilot-server
```

中心服务和升级 socket 停用，配置、历史和账户保留。若要永久下线，先备份，再手动清除 `/etc/ocservpilot/server.json` 和 `/var/lib/ocservpilot/server/`。不要删除同机 Agent 使用的父目录。自定义数据库及 `/var/backups/` 中的升级备份需单独核对。

## 使用 APT 卸载

直接运行 APT 不会执行待传数据检查和附加日志、账户清理。移除 Agent 前，必须先手动从所有 `ocserv` 配置及串联脚本解除 Hook 引用、执行 `occtl reload` 生效，确认待传数据已同步后再设置 `HOOK_DETACHED=yes`。

### 保留数据卸载

`apt remove` 停用并移除服务，保留配置、数据库、断线队列与服务账户；同机部署双端时，`ocpilot` 会自动切换到保留的那一端。

在节点主机卸载 Agent（默认主配置路径）：

```sh
sudo env HOOK_DETACHED=yes apt remove ocservpilot-agent
```

节点使用自定义主配置路径时，在节点主机显式指定 `OCSERV_CONF`：

```sh
sudo env OCSERV_CONF=/etc/ocserv/custom.conf HOOK_DETACHED=yes apt remove ocservpilot-agent
```

在中心主机卸载 Server：

```sh
sudo apt remove ocservpilot-server
```

完成后对应服务停止运行，`/var/lib/ocservpilot/` 下的数据目录仍保留。

### 永久清除数据

`apt purge` 会删除对应角色的 `/etc/ocservpilot/<角色>.json` 和默认数据目录 `/var/lib/ocservpilot/<角色>/`，清除 Agent 时还会删除 `/var/spool/ocservpilot/disconnect/`；系统服务账户与自定义路径下的数据库会保留（已执行过 `apt remove` 后单独运行 `apt purge` 无需再传 `HOOK_DETACHED=yes`）。确认已备份且数据同步完成后执行。

在节点主机永久清除 Agent：

```sh
sudo env HOOK_DETACHED=yes apt purge ocservpilot-agent
```

在中心主机永久清除 Server（将删除所有节点登记、管理员密码与汇总历史）：

```sh
sudo apt purge ocservpilot-server
```

完成后对应角色的配置文件与默认数据库目录均已删除。
