[部署手册](deploy.md) / 手动接入节点

# 手动接入节点

先在中心控制台「节点」页添加节点，记下分配的数字 ID，并保存仅展示一次的节点 Token（每台节点使用独立凭据）；再在节点主机[下载并校验 Agent 包](deploy.md#准备发布包)。

## 安装与填写凭据

Agent 须与 `ocserv` 位于同一网络命名空间，`ocserv` 已启用 `use-occtl = true` 与默认控制套接字，且 `/usr/bin/occtl` 或 `/usr/sbin/occtl` 可执行。

先在节点主机测试查询用户列表：

```sh
sudo occtl --json show users
```

确认输出合法 JSON 数组（无人在线时为 `[]`）后，在节点主机按系统选择一条安装命令，替换为已校验的实际文件名。Debian/Ubuntu：

```sh
sudo apt install ./ocservpilot-agent_0.1.2_$(dpkg --print-architecture).deb
```

Rocky Linux/AlmaLinux：

```sh
sudo dnf install ./ocservpilot-agent-0.1.3-0.rc.2.$(uname -m).rpm
```

安装后服务尚未启动。在节点主机编辑配置：

```sh
sudoedit /etc/ocservpilot/agent.json
```

在 `/etc/ocservpilot/agent.json` 中填入中心地址和凭据（拒绝未知字段）：

```json
{
  "database": "/var/lib/ocservpilot/agent/agent.db",
  "server": "https://pilot.example.com",
  "node_id": 7,
  "token": "REPLACE_WITH_NODE_TOKEN"
}
```

| 字段 | 填写要求 |
| --- | --- |
| `database` | 本地 SQLite 文件绝对路径；保持默认值才能支持[从控制台升级 Agent](upgrade.md#从控制台升级-agent) |
| `server` | 中心 HTTPS 源地址，可带 `1–65535` 端口，不带子路径、查询参数或片段 |
| `node_id` | 控制台「节点」页的正整数 ID，JSON 中直接写数字 |
| `token` | 该节点的完整 Token；明文只写入此文件，避开 URL、命令行和日志 |
| `bootstrap` | 可选，默认 `false`。[空机接入](install.md#新主机先接入-agent)脚本写入 `true`，仅在新数据库首次启动时生效。轮换 Token 时保留原值 |

在节点主机核对配置文件权限与 `sudo` 授权：

```sh
sudo stat -c '%U:%G %a' /etc/ocservpilot/agent.json
sudo visudo -c
sudo -l -U ocservpilot
```

`stat` 应输出 `root:ocservpilot 640`，`visudo -c` 校验通过，`sudo -l` 中 `ocservpilot` 的免密入口仅限 `/usr/bin/ocpilot-agent` 的 `privileged collect`、`privileged execute` 和 `privileged upgrade`。请保留随包安装的 `systemd` 和 `sudoers` 配置，以便 Agent 调用受限采集并读取宿主机 TUN 接口计数。

只有通过脚本明确授权[首装 ocserv](install.md#从控制台首装-ocserv)的新主机才额外允许 `privileged install-ocserv`。另行授权[首次配置与启动](install.md#首次配置与启动)后才允许 `privileged configure-ocserv`。手动设置 `bootstrap` 不会获得这些权限。

## 配置断线 Hook

手动安装不会修改现有 `ocserv` 配置。先检查主配置及附加配置是否已有 `disconnect-script`，在节点主机按实际情况二选一配置。

### 新增断线脚本

尚未配置断线脚本时，在生效的 `ocserv` 配置中加入：

```ini
disconnect-script = /etc/ocservpilot/disconnect-hook
```

### 串联已有断线脚本

已有自定义断线脚本时，新建包装脚本依次运行原脚本与 OcservPilot Hook，两者共享相同的环境变量，并把原脚本退出码原样返回给 `ocserv`。

在节点主机创建 `/usr/local/sbin/ocserv-disconnect-chain`，将第二行换成原脚本路径：

```sh
#!/bin/sh
/usr/local/sbin/vpn-disconnect "$@"; rc=$?
/etc/ocservpilot/disconnect-hook; exit "$rc"
```

确认父目录归 `root` 控制后，在节点主机设置属主和执行权限：

```sh
sudo chown root:root /usr/local/sbin/ocserv-disconnect-chain
sudo chmod 0755 /usr/local/sbin/ocserv-disconnect-chain
```

再将 `ocserv` 配置中的 `disconnect-script` 改为：

```ini
disconnect-script = /usr/local/sbin/ocserv-disconnect-chain
```

### 校验并重载 ocserv

完成配置后，在节点主机校验语法并重载 `ocserv`（非默认路径请替换 `--config` 参数）：

```sh
sudo ocserv --test-config --config /etc/ocserv/ocserv.conf && sudo occtl reload
```

无报错返回即表示新配置已加载，在线 VPN 会话不会断开。

## 启动并运行诊断

在节点主机启用并启动 Agent：

```sh
sudo systemctl enable --now ocservpilot-agent
sudo systemctl is-active ocservpilot-agent
```

确认输出 `active`，在控制台「节点」页等到首次心跳（中心会自动绑定该节点当前数据库的世代 ID），随后在节点主机运行诊断：

```sh
sudo ocpilot doctor agent
```

输出 `[通过] HTTPS 认证通过` 等检查项且退出码为 `0`（无在线用户时跳过 TUN 检查属正常现象），节点即可正常采集。
