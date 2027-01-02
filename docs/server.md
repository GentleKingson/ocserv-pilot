[部署手册](deploy.md) / 手动部署中心

# 手动部署中心

开始前先在中心主机[下载并校验 Server 包](deploy.md#准备发布包)。

> [!TIP]
> 已通过一键脚本 `--skip-caddy` 装妥中心时，直接跳至[配置 HTTPS 反向代理](#配置-https-反向代理)。

## 安装与初始化管理员

在中心主机按系统选择一条安装命令，替换为已校验的实际文件名。Debian/Ubuntu：

```sh
sudo apt install ./ocservpilot-server_0.1.2_$(dpkg --print-architecture).deb
```

Rocky Linux/AlmaLinux：

```sh
sudo dnf install ./ocservpilot-server-0.1.3-0.rc.2.$(uname -m).rpm
```

安装包创建服务账户 `ocservpilot-server`、数据目录 `/var/lib/ocservpilot/server/`（`0700`）和配置文件 `/etc/ocservpilot/server.json`（`root:ocservpilot-server 0640`），不会自动启动服务。

默认配置可直接使用。如需修改回环端口，编辑 `/etc/ocservpilot/server.json`：

```json
{
  "database": "/var/lib/ocservpilot/server/server.db",
  "listen": "127.0.0.1:8080"
}
```

`database` 必须为绝对路径；`listen` 省略时默认 `127.0.0.1:8080`，只接受回环 IP 与非零端口，修改后需同步调整反向代理目标。配置解析拒绝未知字段。

在中心主机的前台交互终端，以中心服务账户初始化管理员密码（程序拒绝以 `root` 直接执行）：

```sh
sudo -u ocservpilot-server ocpilot admin reset-password
```

按提示输入两次密码，终端不回显字符，命令无报错退出表示密码已写入。登录会话有效期为 12 小时。后续可在控制台「管理员 → 修改密码」更新密码（最长 72 字节，不能与原密码相同），也可重跑上述命令重置；两种方式都会使全部已登录会话失效。

## 配置 HTTPS 反向代理

浏览器与 Agent 共用同一 HTTPS 域名。反向代理须保留原始路径，允许至少 `4 MiB` 请求体，并关闭缓存；若前置还有网关或 CDN，同样需放开 `4 MiB` 请求体，并在日志中排除 `Authorization`、`Cookie` 和 `Set-Cookie`。

在中心主机选择以下一种代理方案，将 `pilot.example.com` 换成你的域名。

### Caddy

将站点块写入 `/etc/caddy/Caddyfile`（Caddy 默认透传 `Authorization` 与 `Cookie` 且不缓存响应；启用自动 HTTPS 时确保域名解析与验证端口可达）：

```caddyfile
pilot.example.com {
    request_body {
        max_size 4194304
    }
    reverse_proxy 127.0.0.1:8080
}
```

在中心主机校验并重载 Caddy：

```sh
sudo caddy validate --config /etc/caddy/Caddyfile && sudo systemctl reload caddy
```

输出 `Valid configuration` 且无错误返回后，Caddy 开始转发请求。

### Nginx

准备好证书链与私钥后，在 `http` 加载的目录（如 `/etc/nginx/conf.d/ocservpilot.conf`）写入站点配置：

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

在中心主机校验并重载 Nginx：

```sh
sudo nginx -t && sudo systemctl reload nginx
```

输出 `syntax is ok` 与 `test is successful` 表示代理已加载生效。

## 诊断并启动服务

在中心主机运行本机诊断并启用服务：

```sh
sudo ocpilot doctor server
sudo systemctl enable --now ocservpilot-server
sudo systemctl is-active ocservpilot-server
```

确认诊断全部输出 `[通过]` 且服务状态为 `active`，再用浏览器访问中心 HTTPS 地址登录。接下来可[从控制台复制安装命令](install.md#从控制台接入节点)或[手动接入节点](node.md)。
