# 手动接入节点

[返回部署手册](deploy.md)

在中心的「节点」页添加节点，记下数字 ID，妥善保存**只显示一次的 Token**。每台节点使用独立凭据。在 ocserv 主机[下载并校验 Agent 包](deploy.md#准备发布包)。

## 安装和填写配置

Agent 和 ocserv 必须在同一网络命名空间。启用 `use-occtl` 和默认控制套接字，确认 `/usr/bin/occtl` 或 `/usr/sbin/occtl` 可执行。先运行 `sudo occtl --json show users`，能读到列表后再安装：

```sh
sudo apt install ./ocservpilot-agent_0.1.2_$(dpkg --print-architecture).deb
sudoedit /etc/ocservpilot/agent.json
```

在 `/etc/ocservpilot/agent.json` 中填入中心地址和节点凭据：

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

## 配置断线 Hook

手动安装 DEB 保留现有 ocserv 配置。先检查主配置及附加配置中的 `disconnect-script`，按实际情况选择一种接法。

### 尚未配置断线脚本

在生效的 ocserv 配置中加入一行：

```ini
disconnect-script = /etc/ocservpilot/disconnect-hook
```

### 已有断线脚本

保留原脚本，另建一个脚本依次调用原脚本和 OcservPilot 的 Hook。两者收到相同的环境变量，ocserv 仍会收到原脚本的退出码。

将以下内容保存为 `/usr/local/sbin/ocserv-disconnect-chain`，把第二行的路径换成原脚本的实际路径：

```sh
#!/bin/sh
/usr/local/sbin/vpn-disconnect "$@"; rc=$?
/etc/ocservpilot/disconnect-hook; exit "$rc"
```

确保父目录由 root 控制，再设置新脚本的所有者和执行权限：

```sh
sudo chown root:root /usr/local/sbin/ocserv-disconnect-chain
sudo chmod 0755 /usr/local/sbin/ocserv-disconnect-chain
```

将 ocserv 配置中原有的 `disconnect-script` 改为：

```ini
disconnect-script = /usr/local/sbin/ocserv-disconnect-chain
```

### 检查并重载配置

无论采用哪种接法，都要在节点上执行以下命令。若主配置不在默认位置，请先替换路径：

```sh
sudo ocserv --test-config --config /etc/ocserv/ocserv.conf && sudo occtl reload
```

若检查失败，按报错修正配置后再试。安装程序不会重启 VPN 服务。

## 启动并验证

```sh
sudo systemctl enable --now ocservpilot-agent
sudo systemctl is-active ocservpilot-agent
```

确认服务为 `active`。在「节点」等到首次心跳，中心会把该节点与本地数据库的标识（世代）绑定。此时即可运行诊断，无需在线客户端。

```sh
sudo ocpilot doctor agent
```

接入测试客户端，在「活跃连接」确认上传、下载计数。断开后等下一轮历史同步，在「连接日志」核对断线时间、最终计数和差值。若没有记录，先[检查断线队列](troubleshooting.md#断线后没有记录怎么办)。
