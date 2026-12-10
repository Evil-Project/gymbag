# Docker, Podman, Daemonless y Apple `container`

Las versiones etiquetadas y los envíos de flujo de trabajo publican imágenes OCI estrictas (`oci-mediatypes=true`, sin archivos de atestación extra) en GitHub Container Registry (`GHCR`), además de archivos OCI `.tar` descargables en [GitHub Releases](https://github.com/Evil-Project/gymbag/releases):

- **Linux multiarquitectura (`linux/amd64`, `linux/arm64`)**: `ghcr.io/evil-project/gymbag:latest` (Alpine `3.21`, usuario sin privilegios UID/GID `10001`, `cap_net_bind_service=+ep`)
- **FreeBSD nativo Daemonless (`freebsd/amd64`, `freebsd/arm64`)**: `ghcr.io/evil-project/gymbag:latest-freebsd` (basada en `ghcr.io/daemonless/base-exec:15` para Podman en FreeBSD / `ocijail`)
- **Etiquetas**: `latest`, `<semver>` (p. ej. `0.2.0`), `<major>.<minor>`, `<major>` y SHAs de commit (más etiquetas con sufijo `-freebsd` para FreeBSD)
- **Puertos**: `80` (redirección HTTP + ACME HTTP-01), `443` (pasarela HTTPS) y `8443` (portal de verificación SSH/Minecraft) expuestos por defecto
- **Healthcheck (`Dockerfile`)**: comprobación TCP en `127.0.0.1:${GYMBAG_HTTP_PORT:-80}` cada 30s (`Containerfile` omite `HEALTHCHECK` para constructores OCI puros)

## Inicio rápido con `docker run`

### Opción A: montar un `Gymbagfile` o `gymbag.json`

Crea un `Gymbagfile` en tu directorio actual:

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

Inicia Gymbag con un volumen `/app/certs` persistente para conservar certificados ACME, secretos, cachés de inteligencia de amenazas y cachés de reglas remotas entre recreaciones del contenedor:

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

### Opción B: solo variables de entorno

Si prefieres no montar un archivo de configuración, pasa variables `GYMBAG_*` directamente:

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

### Opción C: exponer SSH, Minecraft y el portal de verificación

Para proteger un servidor SSH o de Minecraft desde Docker, publica el puerto del servicio (`22` o `25565`) junto con el puerto del portal de verificación (`8443`), y pasa `GYMBAG_VERIFY_URL` si quieres usar un dominio propio en el mensaje de desconexión en lugar de la IP del contenedor:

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

Las mismas variables existen para SSH (`GYMBAG_SSH_ENABLED`, `GYMBAG_SSH_PORT`, `GYMBAG_SSH_UPSTREAM`, `GYMBAG_SSH_VERIFY_LEVEL`, `GYMBAG_SSH_PROTECT`).

### Opción D: recarga en caliente (`--watch`)

Sobrescribe `CMD` para pasar `--watch` y que al editar la configuración se recarguen rutas, reglas de firewall y certificados SNI sin reiniciar:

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

::: tip Monta el directorio padre para `--watch`
Los editores que guardan archivos mediante renombrado atómico sustituyen el inodo en el host. Si montas un único archivo (`./Gymbagfile:/app/Gymbagfile:ro`), el contenedor seguirá leyendo el inodo antiguo y `--watch` no detectará los cambios. Monta el directorio padre (`./config:/app/config:ro`) en su lugar.
:::

## Docker Compose con Redis

El archivo `compose.yaml` del repositorio levanta Gymbag junto a `redis:8-alpine`. Con `GYMBAG_REDIS_URL` configurado, Gymbag utiliza su cliente Redis RESP2 en Go puro para que los nonces de desafíos PoW, los límites de tasa de ventana fija y los tickets de verificación y autorizaciones IP de SSH/Minecraft persistan entre reinicios y funcionen entre varios contenedores:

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

En `Gymbagfile`, apunta `reverse_proxy` al servicio de Compose (`http://app:3000`) o a `http://host.docker.internal:3000` si la aplicación corre en el host:

```caddyfile
app.example.com {
    reverse_proxy http://app:3000
    verify 3
    verify_timeout 24h
}
```

Inicia la pila, o compila desde la copia local:

```bash
docker compose up -d
# O compilar localmente:
docker compose up -d --build
```

Un archivo `.env` junto a `compose.yaml` sobrescribe los valores de `Gymbagfile`:

```dotenv
GYMBAG_ACME_EMAIL=ops@example.com
GYMBAG_SSL_PROVIDER=zerossl
GYMBAG_VERIFY_LEVEL=3
GYMBAG_CLEARANCE_TTL=12h
GYMBAG_REMOTE_RULES=https://rules.example.com/waf.rules
```

## Proxy de múltiples contenedores sin archivo de configuración

```yaml
environment:
  GYMBAG_DOMAINS: app.example.com,api.example.com,docs.example.com
  GYMBAG_UPSTREAMS: "app.example.com=http://web:3000;api.example.com=http://api:8080;docs.example.com=http://docs:4000"
  GYMBAG_PROTECT_DOMAINS: app.example.com,docs.example.com
  GYMBAG_VERIFY_LEVEL: "3"
```

## Volúmenes, permisos y notas de seguridad

- **Volumen `/app/certs` persistente**: guarda claves de cuenta ACME, certificados emitidos, archivos de la CA local, el secreto HMAC (`/app/certs/secret`), el token generado de la Admin API (`/app/certs/admin_token`), la caché de inteligencia de amenazas/VPN/IA (`/app/certs/intel-cache`) y la caché de reglas remotas (`/app/certs/rules-cache`). Respáldalo siempre con un volumen nombrado o un directorio en el host.
- **Permisos en montajes bind del host**: Gymbag corre como UID/GID `10001` dentro del contenedor. Si montas `./certs:/app/certs` en lugar de usar un volumen nombrado, hazlo escribible para `10001`:
  ```bash
  mkdir -p ./certs
  sudo chown -R 10001:10001 ./certs
  ```
- **ACME HTTP-01 necesita el puerto `80`**: las CAs públicas validan la propiedad vía `/.well-known/acme-challenge/*` en el puerto `80`, así que mapea `80:80` y `443:443`.
- **`*.internal` local dentro de Docker**: fija `GYMBAG_AUTO_HOSTS=off` (el contenedor no puede editar `/etc/hosts` del host), mapea puertos sin privilegios si hace falta (`-p 8080:80 -p 8443:443`) y copia `/app/certs/ca/neuro-sama-root-ca.pem` del volumen para confiar en él en el host.
- **Admin REST API**: si habilitas `GYMBAG_ADMIN=0.0.0.0:2019` dentro de un contenedor, publícala solo en el loopback del host (`-p 127.0.0.1:2019:2019`): la API usa HTTP sin cifrar. Cada solicitud necesita `Authorization: Bearer <token>`. Define el token con `GYMBAG_ADMIN_TOKEN` (`-e` con `docker run`; el ejemplo de Compose de arriba y el `compose.yaml` del repositorio lo toman de `.env`) o lee el generado con `docker compose exec gymbag cat /app/certs/admin_token`, o con `docker exec gymbag cat /app/certs/admin_token` para los ejemplos de `docker run` de arriba.

## Compilar la imagen localmente

Usa el `Containerfile` en la raíz (OCI puro, sin advertencias de `HEALTHCHECK` exclusivas de Docker), `Dockerfile` o `packaging/daemonless/Containerfile` (nativo de FreeBSD), o ejecuta `packaging/container/build-images.sh`, que detecta automáticamente `container`, `podman` o `docker`:

```bash
# Compilar imagen OCI de Linux detectando el runtime automáticamente (container / podman / docker)
./packaging/container/build-images.sh --target linux --tag gymbag:local

# Compilar con Apple container en macOS (o exportar un tarball OCI)
./packaging/container/build-images.sh --runtime container --tag gymbag:local --oci-out dist/gymbag-oci.tar

# Compilar con Podman en formato OCI
./packaging/container/build-images.sh --runtime podman --tag gymbag:local

# Compilar de forma cruzada el archivo OCI Daemonless de FreeBSD desde Linux/macOS
./packaging/container/build-images.sh --runtime docker --target daemonless --platform freebsd/amd64 --tag gymbag:freebsd --oci-out dist/gymbag-freebsd-amd64.tar
```

También puedes compilar una imagen OCI reproducible directamente con Nix (`nix build .#ociImage` -> tarball `./result`, cargable con `docker load < result`, `podman load -i result` o `container image load -i result`).

## Apple `container` (`github.com/apple/container`)

En Macs con Apple Silicon que ejecuten [`apple/container`](https://github.com/apple/container), inicia el servicio de contenedores y ejecuta la imagen multiarquitectura de GHCR (que selecciona automáticamente `linux/arm64`) o carga un tarball OCI de la release:

```bash
container system start

# Descargar y ejecutar desde GHCR
container run -d \
  --name gymbag \
  -p 80:80 -p 443:443 \
  --cap-add NET_BIND_SERVICE \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro" \
  -v gymbag-certs:/app/certs \
  ghcr.io/evil-project/gymbag:latest

# O cargar un archivo OCI de release y compilar localmente desde Containerfile
container image load -i gymbag_0.2.0_oci_linux_arm64.tar
container build --file Containerfile -t gymbag:local .
```

::: tip Cómo llegar a servicios del host macOS desde `apple/container`
Cada VM de `apple/container` se sitúa en el puente del host (`192.168.64.1` por defecto). Cuando hagas proxy a una app que corre directamente en tu Mac host, apunta `reverse_proxy` a `http://192.168.64.1:3000` (o a la puerta de enlace del puente que muestra `container network inspect default`) si `host.docker.internal` no está configurado.
:::

## Linux sin demonio (Podman y Quadlet)

Ejecuta sin root o a nivel de sistema con **Podman** usando la misma imagen OCI (fíjate en las etiquetas de volumen SELinux `:ro,Z` / `:Z` cuando SELinux esté activo):

```bash
# Podman sin root en puertos sin privilegios del host (8080/8443 -> 80/443 del contenedor)
podman run -d \
  --name gymbag \
  -p 8080:80 -p 8443:443 \
  -v "$(pwd)/Gymbagfile:/app/Gymbagfile:ro,Z" \
  -v gymbag-certs:/app/certs:Z \
  ghcr.io/evil-project/gymbag:latest
```

Para gestionar el contenedor de forma nativa con systemd mediante **Podman Quadlet**, genera o instala una unidad `.container` con `gymbag service`:

```bash
# Quadlet a nivel de usuario (sin root) -> ~/.config/containers/systemd/gymbag.container
./gymbag service install --type quadlet --user --config ./Gymbagfile --start

# O previsualiza y personaliza la plantilla independiente en packaging/quadlet/gymbag.container
./gymbag service render --type quadlet --system --config /etc/gymbag/Gymbagfile
```

## Daemonless.io (Contenedores OCI nativos en FreeBSD)

En FreeBSD con Podman + `ocijail`, `ghcr.io/evil-project/gymbag:latest-freebsd` se ejecuta de forma nativa como una jail de FreeBSD sin VM de Linux (`packaging/daemonless/Containerfile`, basada en `ghcr.io/daemonless/base-exec:15` con `/daemonless/init.d/20-gymbag-init`):

```bash
podman run -d \
  --name gymbag \
  -e PUID=1000 -e PGID=1000 \
  -p 8080:80 -p 8443:443 \
  -v /data/gymbag:/config \
  ghcr.io/evil-project/gymbag:latest-freebsd
```

- `/config/Gymbagfile` se inicializa automáticamente en el primer arranque si falta, y los certificados y cachés persisten bajo `/config/certs`.
- Para enlazar puertos `< 1024` (`80`, `443`, `22`) dentro del contenedor FreeBSD, habilita `sysctl net.inet.ip.portrange.reservedhigh=0` en el host, redirige puertos con `pf`/`ipfw` o pasa `-e DAEMONLESS_USER=root`.
- Consulta `packaging/daemonless/compose.yaml` para ver una definición Compose lista para usar.
