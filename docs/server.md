# 手动部署中心

[返回部署手册](deploy.md)

在中心主机[下载并校验 Server 包](deploy.md#准备发布包)。如果已用 `--skip-caddy` 安装，直接[配置 HTTPS](#配置-https-反向代理)。

## 安装和初始化管理员

```sh
sudo apt install ./ocservpilot-server_0.1.2_$(dpkg --print-architecture).deb
```

安装程序会创建服务账户 `ocservpilot-server`。你可以直接使用默认配置。下面的示例在 `/etc/ocservpilot/server.json` 中显式写出了默认监听地址：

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

按提示输入两次管理员密码，终端会隐藏输入。登录只需密码，会话有效期为 12 小时。

要修改密码，打开「管理员 → 修改密码」，输入当前密码和两次新密码（最多 72 字节）。忘记密码时可再次执行上面的命令。两种方式都会让所有设备退出登录。

## 配置 HTTPS 反向代理

如果安装脚本已配置 Caddy，请直接[检查并启动](#检查并启动)。否则，在中心主机上选择以下一种配置，将 `pilot.example.com` 换成你的域名。

浏览器和 Agent 共用这个域名。两份示例都保留原始请求路径，允许最大 4 MiB 的请求体。如果代理前还有网关，请确保网关也允许至少 4 MiB 的请求体，关闭缓存，并从日志中排除 `Authorization`、`Cookie` 和 `Set-Cookie`。

### Caddy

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

### Nginx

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

## 检查并启动

```sh
sudo ocpilot doctor server
sudo systemctl enable --now ocservpilot-server
sudo systemctl is-active ocservpilot-server
```

看到 `active` 后，用浏览器打开中心的 HTTPS 地址，确认证书有效并登录。接下来可以[复制安装命令](install.md#从控制台接入节点)或[手动接入节点](node.md)。
