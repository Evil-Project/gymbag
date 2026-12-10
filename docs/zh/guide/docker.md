# Docker、Podman、Daemonless 与 Apple `container`

每次打标签发布或手动触发工作流，都会在 GitHub Container Registry（`GHCR`）构建并发布严格符合规范的 OCI 镜像（`oci-mediatypes=true`，无额外 attestation 冗余条目），同时在 [GitHub Releases](https://github.com/Evil-Project/gymbag/releases) 提供可下载的 `.tar` OCI 归档包：

- **Linux 多架构（`linux/amd64`、`linux/arm64`）**：`ghcr.io/evil-project/gymbag:latest`（基于 Alpine `3.21`，非 root UID/GID `10001`，`cap_net_bind_service=+ep`）
- **FreeBSD 原生 Daemonless（`freebsd/amd64`、`freebsd/arm64`）**：`ghcr.io/evil-project/gymbag:latest-freebsd`（基于 `ghcr.io/daemonless/base-exec:15` 构建，适用于 FreeBSD Podman / `ocijail`）
- **标签**：`latest`、`<semver>`（如 `0.2.0`）、`<major>.<minor>`、`<major>` 以及 commit SHA（FreeBSD 镜像对应带有 `-freebsd` 后缀标签）
- **默认暴露端口**：`80`（HTTP 重定向与 ACME HTTP-01）、`443`（HTTPS 网关）与 `8443`（SSH/Minecraft 验证门户）
- **健康检查（`Dockerfile`）**：每 30s 探测一次 `127.0.0.1:${GYMBAG_HTTP_PORT:-80}` TCP 端口（`Containerfile` 省略了 `HEALTHCHECK`，适配纯 OCI 构建器）

## 使用 `docker run` 快速启动

### 方案 A：挂载 `Gymbagfile` 或 `gymbag.json`

在当前目录编写 `Gymbagfile`：

```caddyfile
{
    email ops@example.com
    ssl_provider letsencrypt
    verify_timeout 12h
    remote_rules https://rules.example.com/baseline.rules
    remote_rules_refresh 5m
}

app.example.com {
    reverse_proxy http://host.docker.internal:3000
    verify 3
}
```

挂载持久化卷 `/app/certs`，防止重建容器后 ACME 证书、HMAC 密钥、威胁情报缓存及远程规则缓存丢失：

```bash
docker run -d \
  --name gymbag \
  --restart unless-stopped \
  -p 80:80 \
  -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  --add-host=host.docker.internal:host-gateway \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest
```

### 方案 B：仅用环境变量（不挂载配置文件）

如果不想单独维护配置文件，可以直接传入 `GYMBAG_*` 环境变量：

```bash
docker run -d \
  --name gymbag \
  --restart unless-stopped \
  -p 80:80 \
  -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  --add-host=host.docker.internal:host-gateway \
  -e GYMBAG_DOMAIN=app.example.com \
  -e GYMBAG_UPSTREAM=http://host.docker.internal:3000 \
  -e GYMBAG_ACME_EMAIL=ops@example.com \
  -e GYMBAG_VERIFY_LEVEL=3 \
  -e GYMBAG_VERIFY_TIMEOUT=12h \
  -e GYMBAG_REMOTE_RULES=https://rules.example.com/baseline.rules \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest
```

### 方案 C：暴露 SSH、Minecraft 与验证门户

在 Docker 中防护 SSH 或 Minecraft 服务器时，除了业务端口（`22` 或 `25565`），还需映射验证门户端口（`8443`）；如果不想在断开提示里显示容器 IP，传入 `GYMBAG_VERIFY_URL` 指定域名：

```bash
docker run -d \
  --name gymbag \
  --restart unless-stopped \
  -p 80:80 -p 443:443 \
  -p 25565:25565 -p 8443:8443 \
  --cap-add NET_BIND_SERVICE \
  --add-host=host.docker.internal:host-gateway \
  -e GYMBAG_MC_ENABLED=true \
  -e GYMBAG_MC_UPSTREAM=host.docker.internal:25566 \
  -e GYMBAG_MC_VERIFY_LEVEL=3 \
  -e GYMBAG_VERIFY_URL=https://verify.example.com:8443 \
  -e GYMBAG_VERIFY_PORT=8443 \
  -e GYMBAG_VPN_DETECTION=on \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest
```

SSH 也有对应的一组变量（`GYMBAG_SSH_ENABLED`、`GYMBAG_SSH_PORT`、`GYMBAG_SSH_UPSTREAM`、`GYMBAG_SSH_VERIFY_LEVEL`、`GYMBAG_SSH_PROTECT`）。

### 方案 D：启用热重载（`--watch`）

覆盖 `CMD` 传入 `--watch`，修改配置后无需重启容器即可重载路由、防火墙规则与 SNI 证书：

```bash
docker run -d \
  --name gymbag \
  -p 80:80 -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  -v "$(pwd)/config:/app/config:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest \
  run --config /app/config/Gymbagfile --watch
```

::: tip 使用 `--watch` 时请挂载父目录
许多编辑器保存文件时采用原子重命名，会替换宿主机上的 inode。如果只绑定挂载了单个文件（`./Gymbagfile:/app/Gymbagfile:ro`），容器内看到的仍是旧 inode，`--watch` 无法感知变更。请改为挂载整个父目录（`./config:/app/config:ro`）。
:::

## Docker Compose 搭配 Redis

仓库自带的 `compose.yaml` 将 Gymbag 与 `redis:8-alpine` 编排在一起。设置 `GYMBAG_REDIS_URL` 后，Gymbag 会启用纯 Go RESP2 Redis 客户端，使 PoW 质询 nonce、固定窗口限流计数以及 SSH/Minecraft 验证凭证和 IP 放行记录在容器重启或跨实例间保持共享：

```yaml
services:
  gymbag:
    image: ghcr.io/evil-project/gymbag:latest
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    environment:
      GYMBAG_BIND: 0.0.0.0
      GYMBAG_CONFIG: /app/Gymbagfile
      GYMBAG_REDIS_URL: redis://redis:6379/0
      GYMBAG_ACME_EMAIL: ${GYMBAG_ACME_EMAIL:-}
      GYMBAG_SSL_PROVIDER: ${GYMBAG_SSL_PROVIDER:-}
      GYMBAG_VERIFY_LEVEL: ${GYMBAG_VERIFY_LEVEL:-}
      GYMBAG_CLEARANCE_TTL: ${GYMBAG_CLEARANCE_TTL:-}
      GYMBAG_REMOTE_RULES: ${GYMBAG_REMOTE_RULES:-}
      GYMBAG_REMOTE_RULES_REFRESH: ${GYMBAG_REMOTE_RULES_REFRESH:-}
      GYMBAG_ADMIN: ${GYMBAG_ADMIN:-}
      GYMBAG_ADMIN_TOKEN: ${GYMBAG_ADMIN_TOKEN:-}
    volumes:
      - ./Gymbagfile:/app/Gymbagfile:ro
      - gymbag-certs:/app/certs
    extra_hosts:
      - "host.docker.internal:host-gateway"
    cap_add:
      - NET_BIND_SERVICE
    depends_on:
      redis:
        condition: service_healthy

  app:
    image: your-org/your-web-app:latest
    restart: unless-stopped
    expose:
      - "3000"

  redis:
    image: redis:8-alpine
    restart: unless-stopped
    command: ["redis-server", "--appendonly", "yes"]
    volumes:
      - gymbag-redis:/data
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 5s
      timeout: 3s
      retries: 5

volumes:
  gymbag-certs:
  gymbag-redis:
```

在 `Gymbagfile` 中将 `reverse_proxy` 指向 Compose 服务名（`http://app:3000`）或宿主机进程（`http://host.docker.internal:3000`）：

```caddyfile
app.example.com {
    reverse_proxy http://app:3000
    verify 3
    verify_timeout 24h
}
```

启动服务或基于本地源码构建镜像：

```bash
docker compose up -d
# 或本地构建：
docker compose up -d --build
```

放在 `compose.yaml` 同级目录的 `.env` 文件会自动覆盖 `Gymbagfile` 中的对应配置：

```dotenv
GYMBAG_ACME_EMAIL=ops@example.com
GYMBAG_SSL_PROVIDER=zerossl
GYMBAG_VERIFY_LEVEL=3
GYMBAG_CLEARANCE_TTL=12h
GYMBAG_REMOTE_RULES=https://rules.example.com/waf.rules
```

## 无配置文件代理多个容器

```yaml
environment:
  GYMBAG_DOMAINS: app.example.com,api.example.com,docs.example.com
  GYMBAG_UPSTREAMS: "app.example.com=http://web:3000;api.example.com=http://api:8080;docs.example.com=http://docs:4000"
  GYMBAG_PROTECT_DOMAINS: app.example.com,docs.example.com
  GYMBAG_VERIFY_LEVEL: "3"
```

## 挂载卷、权限与安全说明

- **持久化 `/app/certs` 卷**：该目录存放 ACME 账户密钥、签发证书、本地 CA 文件、HMAC 通行密钥（`/app/certs/secret`）、自动生成的 Admin API 令牌（`/app/certs/admin_token`）、威胁/VPN/AI 情报缓存（`/app/certs/intel-cache`）以及远程规则缓存（`/app/certs/rules-cache`）。务必使用命名卷或宿主机目录持久化。
- **宿主机目录挂载权限**：Gymbag 在容器内以 UID/GID `10001` 运行。如果将宿主机目录绑定挂载到 `/app/certs`（`./certs:/app/certs`）而非使用命名卷，需确保该目录对 `10001` 可写：
  ```bash
  mkdir -p ./certs
  sudo chown -R 10001:10001 ./certs
  ```
- **ACME HTTP-01 需要 `80` 端口**：公网 CA 会通过 `80` 端口请求 `/.well-known/acme-challenge/*` 验证域名归属，因此请映射 `80:80` 和 `443:443`。
- **容器内使用本地域名 `*.internal`**：设置 `GYMBAG_AUTO_HOSTS=off`（容器内无法修改宿主机 `/etc/hosts`），按需映射非特权端口（`-p 8080:80 -p 8443:443`），并将卷内的 `/app/certs/ca/neuro-sama-root-ca.pem` 拷出到宿主机导入信任。
- **Admin REST API**：如果在容器内开启 `GYMBAG_ADMIN=0.0.0.0:2019`，宿主机侧只能发布到回环地址（`-p 127.0.0.1:2019:2019`），因为该 API 使用明文 HTTP。每个请求都需要 `Authorization: Bearer <token>`。可以用 `GYMBAG_ADMIN_TOKEN` 设置令牌（`docker run` 使用 `-e`；上面的 Compose 示例和仓库的 `compose.yaml` 都会从 `.env` 传入），或用 `docker compose exec gymbag cat /app/certs/admin_token`（上面的 `docker run` 示例则用 `docker exec gymbag cat /app/certs/admin_token`）读取自动生成的令牌。

## 本地构建镜像

可使用根目录的 `Containerfile`（纯 OCI 格式，不会出现仅 Docker 支持的 `HEALTHCHECK` 警告）、`Dockerfile` 或 `packaging/daemonless/Containerfile`（原生 FreeBSD），也可直接运行会自动检测 `container`、`podman` 或 `docker` 的 `packaging/container/build-images.sh`：

```bash
# 自动检测运行时（container / podman / docker）构建 Linux OCI 镜像
./packaging/container/build-images.sh --target linux --tag gymbag:local

# 在 macOS 上使用 Apple container 构建（或导出为 OCI tarball）
./packaging/container/build-images.sh --runtime container --tag gymbag:local --oci-out dist/gymbag-oci.tar

# 使用 Podman 以 OCI 格式构建
./packaging/container/build-images.sh --runtime podman --tag gymbag:local

# 在 Linux/macOS 上交叉构建 FreeBSD Daemonless OCI 归档包
./packaging/container/build-images.sh --runtime docker --target daemonless --platform freebsd/amd64 --tag gymbag:freebsd --oci-out dist/gymbag-freebsd-amd64.tar
```

也可以直接通过 Nix 构建可复现的 OCI 镜像（`nix build .#ociImage` 会生成 `./result` 压缩包，可通过 `docker load < result`、`podman load -i result` 或 `container image load -i result` 导入）。

## Apple `container`（`github.com/apple/container`）

在运行 [`apple/container`](https://github.com/apple/container) 的 Apple Silicon Mac 上，启动容器系统服务后即可直接运行 GHCR 多架构镜像（会自动选用 `linux/arm64`）或导入 Release 中的 OCI tarball：

```bash
container system start

# 从 GHCR 拉取并运行
container run -d \
  --name gymbag \
  -p 80:80 -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest

# 或导入 Release OCI 归档包，以及通过 Containerfile 本地构建
container image load -i gymbag_0.2.0_oci_linux_arm64.tar
container build --file Containerfile -t gymbag:local .
```

::: tip 从 `apple/container` 访问 macOS 宿主机服务
每个 `apple/container` 虚拟机都连接在宿主机网桥上（默认为 `192.168.64.1`）。当反代直接运行在 Mac 宿主机上的应用时，如果未配置 `host.docker.internal`，请将 `reverse_proxy` 指向 `http://192.168.64.1:3000`（或 `container network inspect default` 中显示的网桥网关地址）。
:::

## Daemonless Linux（Podman 与 Quadlet）

使用 **Podman** 以无 root（rootless）或系统级模式运行同一份 OCI 镜像（若宿主机启用了 SELinux，注意使用 `:ro,Z` / `:Z` 卷标签）：

```bash
# 无 root Podman 映射到非特权宿主机端口（8080/8443 -> 容器 80/443）
podman run -d \
  --name gymbag \
  -p 8080:80 -p 8443:443 \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro,Z" \
  -v gymbag-certs:/app/certs:Z \
  ghcr.io/evil-project/gymbag:latest
```

若要通过 **Podman Quadlet** 让 systemd 原生托管该容器，可用 `gymbag service` 生成或安装 `.container` 单元文件：

```bash
# 用户级（rootless）Quadlet -> ~/.config/containers/systemd/gymbag.container
./gymbag service install --type quadlet --user --config ./Gymbagfile --start

# 或预览/自定义 packaging/quadlet/gymbag.container 中的独立模板
./gymbag service render --type quadlet --system --config /etc/gymbag/Gymbagfile
```

## Daemonless.io（原生 FreeBSD OCI 容器）

在配备 Podman + `ocijail` 的 FreeBSD 上，`ghcr.io/evil-project/gymbag:latest-freebsd` 无需 Linux 虚拟机即可作为原生 FreeBSD jail 运行（`packaging/daemonless/Containerfile`，基于 `ghcr.io/daemonless/base-exec:15` 构建并附带 `/daemonless/init.d/20-gymbag-init`）：

```bash
podman run -d \
  --name gymbag \
  -e PUID=1000 -e PGID=1000 \
  -p 8080:80 -p 8443:443 \
  -v /data/gymbag:/config \
  ghcr.io/evil-project/gymbag:latest-freebsd
```

- 首次启动时若 `/config/Gymbagfile` 不存在会自动生成默认配置，证书与缓存持久化保存在 `/config/certs` 下。
- 若要在 FreeBSD 容器内绑定 `< 1024` 端口（`80`、`443`、`22`），可在宿主机启用 `sysctl net.inet.ip.portrange.reservedhigh=0`、通过 `pf`/`ipfw` 转发端口，或传入 `-e DAEMONLESS_USER=root`。
- 现成的 Compose 配置模板见 `packaging/daemonless/compose.yaml`。
