# Docker, Podman, Daemonless & Apple `container`

Tagged releases and workflow dispatches publish strict OCI images (`oci-mediatypes=true`, no attestation clutter) on GitHub Container Registry (`GHCR`), plus downloadable `.tar` OCI archives on [GitHub Releases](https://github.com/Evil-Project/gymbag/releases):

- **Linux multi-arch (`linux/amd64`, `linux/arm64`)**: `ghcr.io/evil-project/gymbag:latest` (Alpine `3.21`, non-root UID/GID `10001`, `cap_net_bind_service=+ep`)
- **FreeBSD native Daemonless (`freebsd/amd64`, `freebsd/arm64`)**: `ghcr.io/evil-project/gymbag:latest-freebsd` (built on `ghcr.io/daemonless/base-exec:15` for FreeBSD Podman / `ocijail`)
- **Tags**: `latest`, `<semver>` (e.g. `0.2.0`), `<major>.<minor>`, `<major>`, and commit SHAs (plus `-freebsd` suffixed tags for FreeBSD)
- **Ports**: `80` (HTTP redirect + ACME HTTP-01), `443` (HTTPS gateway), and `8443` (SSH/Minecraft verify portal) exposed by default
- **Healthcheck (`Dockerfile`)**: TCP probe on `127.0.0.1:${GYMBAG_HTTP_PORT:-80}` every 30s (`Containerfile` omits `HEALTHCHECK` for pure OCI builders)

## Quick Start with `docker run`

### Option A: Mount a `Gymbagfile` or `gymbag.json`

Write a `Gymbagfile` in your current directory:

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

Start Gymbag with a persistent `/app/certs` volume so ACME certs, secrets, threat-intel caches, and remote-rule caches survive container rebuilds:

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

### Option B: Environment Variables Only

If you don't want to mount a config file, pass `GYMBAG_*` variables directly:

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

### Option C: Exposing SSH, Minecraft & Verify Portal

To protect an SSH server or Minecraft server from Docker, publish the service port (`22` or `25565`) plus the verification portal port (`8443`), and pass `GYMBAG_VERIFY_URL` if you want a custom domain in the disconnect banner instead of the container's IP:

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

The same variables work for SSH (`GYMBAG_SSH_ENABLED`, `GYMBAG_SSH_PORT`, `GYMBAG_SSH_UPSTREAM`, `GYMBAG_SSH_VERIFY_LEVEL`, `GYMBAG_SSH_PROTECT`).

### Option D: Hot Reload (`--watch`)

Override `CMD` to pass `--watch` so editing the config reloads routes, firewall rules, and SNI certificates without restarting:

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

::: tip Mount the Parent Directory for `--watch`
Editors that save files via atomic rename replace the host inode. If you bind-mount a single file (`./Gymbagfile:/app/Gymbagfile:ro`), the container keeps reading the old inode and `--watch` will not pick up edits. Mount the parent directory (`./config:/app/config:ro`) instead.
:::

## Docker Compose with Redis

The repository's `compose.yaml` runs Gymbag next to `redis:8-alpine`. With `GYMBAG_REDIS_URL` set, Gymbag uses its pure-Go RESP2 client so PoW challenge nonces, fixed-window rate limits, and SSH/Minecraft verification tickets and IP clearances persist across restarts and work across multiple containers:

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

In `Gymbagfile`, point `reverse_proxy` at the Compose service (`http://app:3000`) or `http://host.docker.internal:3000` for host-bound apps:

```caddyfile
app.example.com {
    reverse_proxy http://app:3000
    verify 3
    verify_timeout 24h
}
```

Start the stack, or build from the local checkout:

```bash
docker compose up -d
# Or build locally:
docker compose up -d --build
```

A `.env` file sitting next to `compose.yaml` overrides values in `Gymbagfile`:

```dotenv
GYMBAG_ACME_EMAIL=ops@example.com
GYMBAG_SSL_PROVIDER=zerossl
GYMBAG_VERIFY_LEVEL=3
GYMBAG_CLEARANCE_TTL=12h
GYMBAG_REMOTE_RULES=https://rules.example.com/waf.rules
```

## Proxying Multiple Containers Without a Config File

```yaml
environment:
  GYMBAG_DOMAINS: app.example.com,api.example.com,docs.example.com
  GYMBAG_UPSTREAMS: "app.example.com=http://web:3000;api.example.com=http://api:8080;docs.example.com=http://docs:4000"
  GYMBAG_PROTECT_DOMAINS: app.example.com,docs.example.com
  GYMBAG_VERIFY_LEVEL: "3"
```

## Volumes, Permissions & Security Notes

- **Persistent `/app/certs` volume**: Stores ACME account keys, issued certificates, Local CA files, the HMAC clearance secret (`/app/certs/secret`), the generated Admin API token (`/app/certs/admin_token`), the threat/VPN/AI intel cache (`/app/certs/intel-cache`), and the remote-rule cache (`/app/certs/rules-cache`). Always back this with a named volume or host directory.
- **Host bind mount permissions**: Gymbag runs as UID/GID `10001` inside the container. If you bind-mount `./certs:/app/certs` instead of using a named volume, make it writable by `10001`:
  ```bash
  mkdir -p ./certs
  sudo chown -R 10001:10001 ./certs
  ```
- **ACME HTTP-01 needs port `80`**: Public CAs validate ownership via `/.well-known/acme-challenge/*` on port `80`, so map `80:80` and `443:443`.
- **Local `*.internal` inside Docker**: Set `GYMBAG_AUTO_HOSTS=off` (the container cannot edit the host's `/etc/hosts`), map unprivileged ports if needed (`-p 8080:80 -p 8443:443`), and copy `/app/certs/ca/neuro-sama-root-ca.pem` out of the volume to trust it on the host.
- **Admin REST API**: If you enable `GYMBAG_ADMIN=0.0.0.0:2019` inside a container, publish it on host loopback only (`-p 127.0.0.1:2019:2019`): the API speaks plain HTTP. Every request needs `Authorization: Bearer <token>`. Set the token with `GYMBAG_ADMIN_TOKEN` (`-e` for `docker run`; the Compose example above and the repository's `compose.yaml` pass it on from `.env`), or read the generated one with `docker compose exec gymbag cat /app/certs/admin_token`, or `docker exec gymbag cat /app/certs/admin_token` for the `docker run` examples above.

## Building the Image Locally

Use the root `Containerfile` (pure OCI, no Docker-only `HEALTHCHECK` warning), `Dockerfile`, or `packaging/daemonless/Containerfile` (FreeBSD native), or run `packaging/container/build-images.sh` which auto-detects `container`, `podman`, or `docker`:

```bash
# Build Linux OCI image with auto-detected runtime (container / podman / docker)
./packaging/container/build-images.sh --target linux --tag gymbag:local

# Build with Apple container on macOS (or export an OCI tarball)
./packaging/container/build-images.sh --runtime container --tag gymbag:local --oci-out dist/gymbag-oci.tar

# Build with Podman in OCI format
./packaging/container/build-images.sh --runtime podman --tag gymbag:local

# Cross-build the FreeBSD Daemonless OCI archive from Linux/macOS
./packaging/container/build-images.sh --runtime docker --target daemonless --platform freebsd/amd64 --tag gymbag:freebsd --oci-out dist/gymbag-freebsd-amd64.tar
```

You can also build a reproducible OCI image directly via Nix (`nix build .#ociImage` -> `./result` tarball, loadable with `docker load < result`, `podman load -i result`, or `container image load -i result`).

## Apple `container` (`github.com/apple/container`)

On Apple Silicon Macs running [`apple/container`](https://github.com/apple/container), start the container system service and run the multi-arch GHCR image (which automatically selects `linux/arm64`) or load a release OCI tarball:

```bash
container system start

# Pull and run from GHCR
container run -d \
  --name gymbag \
  -p 80:80 -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest

# Or load a release OCI archive and build locally from Containerfile
container image load -i gymbag_0.2.0_oci_linux_arm64.tar
container build --file Containerfile -t gymbag:local .
```

::: tip Reaching macOS Host Services from `apple/container`
Each `apple/container` VM sits on the host bridge (`192.168.64.1` by default). When proxying an app running directly on your Mac host, point `reverse_proxy` at `http://192.168.64.1:3000` (or the bridge gateway shown in `container network inspect default`) if `host.docker.internal` is not configured.
:::

## Daemonless Linux (Podman & Quadlet)

Run rootless or system-wide with **Podman** using the same OCI image (notice `:ro,Z` / `:Z` SELinux volume labels when SELinux is active):

```bash
# Rootless Podman on unprivileged host ports (8080/8443 -> container 80/443)
podman run -d \
  --name gymbag \
  -p 8080:80 -p 8443:443 \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro,Z" \
  -v gymbag-certs:/app/certs:Z \
  ghcr.io/evil-project/gymbag:latest
```

To manage the container natively with systemd via **Podman Quadlet**, generate or install a `.container` unit with `gymbag service`:

```bash
# User-level (rootless) Quadlet -> ~/.config/containers/systemd/gymbag.container
./gymbag service install --type quadlet --user --config ./Gymbagfile --start

# Or preview / customize the standalone template in packaging/quadlet/gymbag.container
./gymbag service render --type quadlet --system --config /etc/gymbag/Gymbagfile
```

## Daemonless.io (Native FreeBSD OCI Containers)

On FreeBSD with Podman + `ocijail`, `ghcr.io/evil-project/gymbag:latest-freebsd` runs natively as a FreeBSD jail without a Linux VM (`packaging/daemonless/Containerfile`, built on `ghcr.io/daemonless/base-exec:15` with `/daemonless/init.d/20-gymbag-init`):

```bash
podman run -d \
  --name gymbag \
  -e PUID=1000 -e PGID=1000 \
  -p 8080:80 -p 8443:443 \
  -v /data/gymbag:/config \
  ghcr.io/evil-project/gymbag:latest-freebsd
```

- `/config/Gymbagfile` is seeded automatically on first boot if missing, and certificates/caches persist under `/config/certs`.
- To bind ports `< 1024` (`80`, `443`, `22`) inside the FreeBSD container, either enable `sysctl net.inet.ip.portrange.reservedhigh=0` on the host, redirect ports with `pf`/`ipfw`, or set `-e DAEMONLESS_USER=root`.
- See `packaging/daemonless/compose.yaml` for a ready-to-use Compose definition.
