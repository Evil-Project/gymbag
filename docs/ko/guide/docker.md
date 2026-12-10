# Docker, Podman, Daemonless & Apple `container`

릴리스 태그와 워크플로 디스패치마다 GitHub Container Registry(`GHCR`)에 엄격한 OCI 이미지(`oci-mediatypes=true`, 불필요한 attestation 제외)가 게시되며, [GitHub Releases](https://github.com/Evil-Project/gymbag/releases)에는 다운로드 가능한 `.tar` OCI 아카이브가 첨부됩니다.

- **Linux 멀티 아키텍처 (`linux/amd64`, `linux/arm64`)**: `ghcr.io/evil-project/gymbag:latest` (Alpine `3.21`, 비루트 UID/GID `10001`, `cap_net_bind_service=+ep`)
- **FreeBSD 네이티브 Daemonless (`freebsd/amd64`, `freebsd/arm64`)**: `ghcr.io/evil-project/gymbag:latest-freebsd` (FreeBSD Podman / `ocijail`용 `ghcr.io/daemonless/base-exec:15` 기반)
- **태그**: `latest`, `<semver>` (예: `0.2.0`), `<major>.<minor>`, `<major>`, 커밋 SHA (FreeBSD는 `-freebsd` 접미사 태그)
- **포트**: 기본 노출 포트는 `80` (HTTP 리다이렉트 + ACME HTTP-01), `443` (HTTPS 게이트웨이), `8443` (SSH/Minecraft 인증 포털)
- **헬스체크 (`Dockerfile`)**: 30초마다 `127.0.0.1:${GYMBAG_HTTP_PORT:-80}` TCP 프로브 (`Containerfile`은 순수 OCI 빌더 호환을 위해 `HEALTHCHECK`를 생략)

## `docker run`으로 빠른 시작

### 옵션 A: `Gymbagfile` 또는 `gymbag.json` 마운트

현재 디렉터리에 `Gymbagfile`을 작성합니다.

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

ACME 인증서, 시크릿, 위협 인텔 캐시, 원격 규칙 캐시가 컨테이너 재빌드 후에도 남도록 `/app/certs` 영구 볼륨을 붙여 실행합니다.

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

### 옵션 B: 환경 변수만 사용

설정 파일을 마운트하지 않으려면 `GYMBAG_*` 환경 변수를 직접 전달합니다.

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

### 옵션 C: SSH, Minecraft 및 인증 포털 노출

Docker에서 SSH 서버나 Minecraft 서버를 보호하려면 해당 서비스 포트(`22` 또는 `25565`)와 함께 인증 포털 포트(`8443`)를 열고, 연결 해제 배너에 컨테이너 IP 대신 사용자 지정 도메인을 띄우려면 `GYMBAG_VERIFY_URL`을 지정하세요.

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

SSH에도 동일한 형태의 변수(`GYMBAG_SSH_ENABLED`, `GYMBAG_SSH_PORT`, `GYMBAG_SSH_UPSTREAM`, `GYMBAG_SSH_VERIFY_LEVEL`, `GYMBAG_SSH_PROTECT`)를 그대로 씁니다.

### 옵션 D: 핫 리로드 (`--watch`)

`CMD`를 덮어써서 `--watch`를 전달하면 설정 파일 편집 시 컨테이너 재시작 없이 라우트, 방화벽 규칙, SNI 인증서를 다시 불러옵니다.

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

::: tip `--watch` 사용 시 상위 디렉터리를 마운트하세요
원자적 rename으로 파일을 저장하는 에디터는 호스트 inode를 새로 만듭니다. 단일 파일만 바인드 마운트(`./Gymbagfile:/app/Gymbagfile:ro`)하면 컨테이너가 예전 inode를 계속 읽으므로 `--watch`가 수정 사항을 못 봅니다. 대신 상위 디렉터리(`./config:/app/config:ro`)를 마운트하세요.
:::

## Redis와 함께 사용하는 Docker Compose

저장소의 `compose.yaml`은 Gymbag 옆에 `redis:8-alpine`을 띄웁니다. `GYMBAG_REDIS_URL`을 설정하면 순수 Go RESP2 클라이언트를 통해 PoW 챌린지 논스, 고정 윈도우 속도 제한, SSH/Minecraft 인증 티켓과 IP 인증 기록을 재시작 및 여러 컨테이너 간에 유지·공유합니다.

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

`Gymbagfile`에서는 Compose 서비스(`http://app:3000`)나 호스트에 바인딩된 앱(`http://host.docker.internal:3000`)으로 `reverse_proxy`를 지정합니다.

```caddyfile
app.example.com {
    reverse_proxy http://app:3000
    verify 3
    verify_timeout 24h
}
```

스택을 시작하거나 로컬 체크아웃에서 직접 빌드해 띄웁니다.

```bash
docker compose up -d
# 또는 로컬 빌드:
docker compose up -d --build
```

`compose.yaml` 옆에 `.env` 파일을 두면 `Gymbagfile` 값을 덮어씁니다.

```dotenv
GYMBAG_ACME_EMAIL=ops@example.com
GYMBAG_SSL_PROVIDER=zerossl
GYMBAG_VERIFY_LEVEL=3
GYMBAG_CLEARANCE_TTL=12h
GYMBAG_REMOTE_RULES=https://rules.example.com/waf.rules
```

## 설정 파일 없이 여러 컨테이너 프록시하기

```yaml
environment:
  GYMBAG_DOMAINS: app.example.com,api.example.com,docs.example.com
  GYMBAG_UPSTREAMS: "app.example.com=http://web:3000;api.example.com=http://api:8080;docs.example.com=http://docs:4000"
  GYMBAG_PROTECT_DOMAINS: app.example.com,docs.example.com
  GYMBAG_VERIFY_LEVEL: "3"
```

## 볼륨, 권한 및 보안 참고사항

- **영구 `/app/certs` 볼륨**: ACME 계정 키, 발급된 인증서, 로컬 CA 파일, HMAC 클리어런스 시크릿(`/app/certs/secret`), 자동 생성된 Admin API 토큰(`/app/certs/admin_token`), 위협/VPN/AI 인텔 캐시(`/app/certs/intel-cache`), 원격 규칙 캐시(`/app/certs/rules-cache`)를 저장합니다. 항상 명명된 볼륨이나 호스트 디렉터리로 유지하세요.
- **호스트 바인드 마운트 권한**: Gymbag은 컨테이너 내부에서 UID/GID `10001`로 실행됩니다. 명명된 볼륨 대신 `./certs:/app/certs`를 바인드 마운트하려면 `10001`이 쓸 수 있도록 권한을 맞춰 주세요.
  ```bash
  mkdir -p ./certs
  sudo chown -R 10001:10001 ./certs
  ```
- **ACME HTTP-01을 위해 `80` 포트 필요**: 공인 CA는 `80` 포트의 `/.well-known/acme-challenge/*`로 소유권을 검증하므로 `80:80`과 `443:443`을 매핑해야 합니다.
- **Docker 내부 로컬 `*.internal`**: 컨테이너는 호스트 `/etc/hosts`를 수정할 수 없으므로 `GYMBAG_AUTO_HOSTS=off`를 설정하고, 필요하면 비권한 포트(`-p 8080:80 -p 8443:443`)를 매핑한 뒤 볼륨에서 `/app/certs/ca/neuro-sama-root-ca.pem`을 꺼내 호스트에서 신뢰 등록하세요.
- **Admin REST API**: 컨테이너에서 `GYMBAG_ADMIN=0.0.0.0:2019`를 연 경우 호스트의 루프백에만 공개하세요(`-p 127.0.0.1:2019:2019`). API는 암호화되지 않은 HTTP를 사용합니다. 모든 요청에는 `Authorization: Bearer <token>`이 필요합니다. 토큰은 `GYMBAG_ADMIN_TOKEN`으로 설정하거나(`docker run`에서는 `-e`, 위의 Compose 예시와 저장소의 `compose.yaml`은 `.env`에서 전달), 자동 생성된 토큰을 `docker compose exec gymbag cat /app/certs/admin_token`(위의 `docker run` 예시에서는 `docker exec gymbag cat /app/certs/admin_token`)으로 읽으세요.

## 로컬에서 이미지 빌드하기

루트 `Containerfile`(순수 OCI, Docker 전용 `HEALTHCHECK` 경고 없음), `Dockerfile`, 또는 `packaging/daemonless/Containerfile`(FreeBSD 네이티브)을 사용하거나, `container`, `podman`, `docker`를 자동 감지하는 `packaging/container/build-images.sh`를 실행하세요.

```bash
# 자동 감지된 런타임(container / podman / docker)으로 Linux OCI 이미지 빌드
./packaging/container/build-images.sh --target linux --tag gymbag:local

# macOS에서 Apple container로 빌드 (또는 OCI 타볼 내보내기)
./packaging/container/build-images.sh --runtime container --tag gymbag:local --oci-out dist/gymbag-oci.tar

# Podman으로 OCI 형식 빌드
./packaging/container/build-images.sh --runtime podman --tag gymbag:local

# Linux/macOS에서 FreeBSD Daemonless OCI 아카이브 크로스 빌드
./packaging/container/build-images.sh --runtime docker --target daemonless --platform freebsd/amd64 --tag gymbag:freebsd --oci-out dist/gymbag-freebsd-amd64.tar
```

Nix를 통해 재현 가능한 OCI 이미지를 직접 빌드할 수도 있습니다(`nix build .#ociImage` -> `./result` 타볼 생성; `docker load < result`, `podman load -i result`, `container image load -i result`로 로드 가능).

## Apple `container` (`github.com/apple/container`)

[`apple/container`](https://github.com/apple/container)를 실행하는 Apple Silicon Mac에서는 컨테이너 시스템 서비스를 시작한 뒤 멀티 아키텍처 GHCR 이미지(자동으로 `linux/arm64` 선택)를 실행하거나 릴리스 OCI 타볼을 불러옵니다.

```bash
container system start

# GHCR에서 풀 및 실행
container run -d \
  --name gymbag \
  -p 80:80 -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest

# 또는 릴리스 OCI 아카이브 로드 및 Containerfile로 로컬 빌드
container image load -i gymbag_0.2.0_oci_linux_arm64.tar
container build --file Containerfile -t gymbag:local .
```

::: tip `apple/container`에서 macOS 호스트 서비스로 연결하기
각 `apple/container` VM은 호스트 브리지(기본값 `192.168.64.1`) 위에 위치합니다. Mac 호스트에서 직접 실행 중인 앱을 프록시할 때 `host.docker.internal`이 설정되어 있지 않다면 `reverse_proxy` 대상을 `http://192.168.64.1:3000`(또는 `container network inspect default`에 표시되는 브리지 게이트웨이)으로 지정하세요.
:::

## Daemonless Linux (Podman & Quadlet)

동일한 OCI 이미지로 **Podman**을 루트리스 또는 시스템 전체 모드로 실행할 수 있습니다(SELinux가 활성화된 경우 `:ro,Z` / `:Z` SELinux 볼륨 레이블을 지정하세요).

```bash
# 비권한 호스트 포트(8080/8443 -> 컨테이너 80/443)에서 루트리스 Podman 실행
podman run -d \
  --name gymbag \
  -p 8080:80 -p 8443:443 \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro,Z" \
  -v gymbag-certs:/app/certs:Z \
  ghcr.io/evil-project/gymbag:latest
```

**Podman Quadlet**을 통해 systemd로 컨테이너를 네이티브 관리하려면 `gymbag service`로 `.container` 유닛을 생성하거나 설치하세요.

```bash
# 사용자 수준(루트리스) Quadlet -> ~/.config/containers/systemd/gymbag.container
./gymbag service install --type quadlet --user --config ./Gymbagfile --start

# 또는 packaging/quadlet/gymbag.container의 독립 템플릿 미리 보기/커스터마이징
./gymbag service render --type quadlet --system --config /etc/gymbag/Gymbagfile
```

## Daemonless.io (네이티브 FreeBSD OCI 컨테이너)

FreeBSD의 Podman + `ocijail` 환경에서는 `ghcr.io/evil-project/gymbag:latest-freebsd`가 Linux VM 없이 네이티브 FreeBSD jail로 실행됩니다(`packaging/daemonless/Containerfile`, `/daemonless/init.d/20-gymbag-init`이 포함된 `ghcr.io/daemonless/base-exec:15` 기반).

```bash
podman run -d \
  --name gymbag \
  -e PUID=1000 -e PGID=1000 \
  -p 8080:80 -p 8443:443 \
  -v /data/gymbag:/config \
  ghcr.io/evil-project/gymbag:latest-freebsd
```

- 첫 부팅 시 `/config/Gymbagfile`이 없으면 자동으로 시드 파일이 생성되며, 인증서와 캐시는 `/config/certs` 아래에 유지됩니다.
- FreeBSD 컨테이너 내부에서 `< 1024` 포트(`80`, `443`, `22`)에 바인딩하려면 호스트에서 `sysctl net.inet.ip.portrange.reservedhigh=0`을 활성화하거나, `pf`/`ipfw`로 포트를 리다이렉트하거나, `-e DAEMONLESS_USER=root`를 지정하세요.
- 바로 사용할 수 있는 Compose 정의는 `packaging/daemonless/compose.yaml`을 참고하세요.
