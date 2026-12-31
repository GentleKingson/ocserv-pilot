# 保留数据卸载或永久清除

[返回部署手册](deploy.md)

卸载中心请用 [APT](#手动使用-apt)。卸载节点可在安装菜单选择「3) 卸载 Agent」，也可用下方命令。脚本需要 Python 3，无需 Token 或 DEB，不重启 VPN，不影响同机 Server 和中心历史。

## 卸载 Agent，保留数据

默认保留配置、Token、数据库、断线队列和服务账户。卸载后停止采集。要沿用原世代，手动装回相同版本的 DEB，恢复 Hook 并启用、启动服务。

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent
```

## 永久清除 Agent 数据

> [!WARNING]
> `--purge` 会删除配置、默认数据目录和断线队列。先备份并确认数据已同步。重装后需在中心确认新数据库 ID。永久下线时，清除成功后再到「节点」吊销 Token。

在终端输入 `PURGE` 确认。已经卸载但保留数据的节点也可使用这条命令：

```sh
curl -fsSL https://raw.githubusercontent.com/GentleKingson/ocserv-pilot/main/install.sh | sudo bash -s -- uninstall agent --purge
```

## 脚本会检查什么？

**断线 Hook**：脚本按安装记录查找主配置，旧版默认 `/etc/ocserv/ocserv.conf`。其他路径在 `sudo` 和 `bash` 之间加 `OCSERV_CONF=/实际路径/ocserv.conf`。脚本只自动删除唯一且与模板完全一致的 Hook 行，校验后原子替换并执行 `occtl reload`。

如果有第三方脚本、附加配置或无法确认引用，先手动解除所有项目引用，恢复原入口并使配置生效，再加 `HOOK_DETACHED=yes` 重跑。遇到并发编辑或重载失败，按提示核对配置。

**未同步的数据**：永久清除前检查断线队列、小时流量、连接日志和命令结果。运行中每轮最多等约 75 秒，停服后再查。仍有积压或检查失败时，脚本拒绝清除。先恢复同步；已经卸载的节点需手动装回 DEB 补传。

**文件和账户**：脚本按 `/etc/ocservpilot/.agent-install.json` 的路径和摘要清理匹配的日志与备份，按 `.agent-account` 清理安装时新建且未另作他用的账户和组。默认数据目录会整目录删除；自定义数据库需自行核对。

看到「服务账户或组未完全清理」时，检查属主或属组为 `ocservpilot` 的文件，包括 `/run/sudo/ts/` 时间戳。清除后账户记录已移除，重跑不会补删。确认没有其他用途后再手动处理。

## 手动使用 APT

移除 Agent 前，先从所有配置和串联脚本解除 Hook 引用，恢复原断线入口并使配置生效。确认断线队列已处理、待传数据已获中心确认，再设置 `HOOK_DETACHED=yes`。直接运行 APT 不会执行一键脚本的同步检查和额外清理。

### 保留数据

按角色选一条命令。`remove` 停用并移除服务，保留配置、数据库、断线队列和账户。如果同机还安装了另一端，`ocpilot` 会切换到保留的那一端。

- 仅卸载 Agent：`sudo env HOOK_DETACHED=yes apt remove ocservpilot-agent`
- 仅卸载 Server：`sudo apt remove ocservpilot-server`

### 自定义 ocserv 配置路径

手动解除 Hook 并使配置生效后，指定实际主配置路径。已 `remove` 后单独 `purge` 无需再次确认。

```sh
sudo env OCSERV_CONF=/etc/ocserv/custom.conf HOOK_DETACHED=yes apt remove ocservpilot-agent
```

### 永久清除数据

确认已备份且数据同步完毕后，才将相应命令中的 `remove` 换成 `purge`。APT 会删除该角色的配置和默认数据目录，清除 Agent 时还会删除断线队列。服务账户会保留。自定义路径下的数据库需单独核对。重装 Agent 后，需在中心确认新数据库 ID。
