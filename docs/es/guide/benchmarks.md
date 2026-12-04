# Benchmarks y Rendimiento

Estas cifras miden cuánta sobrecarga añade Gymbag con el WAF, las reglas base de bloqueo y la detección de IA/tráfico sospechoso activados frente a operar como un proxy inverso TLS plano.

## Entorno de pruebas y metodología

Todas las pruebas se ejecutaron en la misma máquina bajo ajustes idénticos, terminando TLS 1.3 con el **mismo certificado ECDSA P-256** y haciendo proxy hacia el **mismo servidor upstream HTTP/1.1 en Go** que devuelve un cuerpo de `1 KiB` (`1024` bytes):

| Parámetro | Valor |
| :--- | :--- |
| **Hardware** | Apple M4 (CPU de 10 núcleos, 16 GiB RAM) |
| **SO / Runtime** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.0` |
| **Proxies probados** | **Gymbag** `v0.2.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **Concurrencia** | `64` workers concurrentes (`8` conexiones TCP multiplexadas para HTTP/2) |
| **Ventana** | `2s` de calentamiento + `8s` de medición por escenario (un servidor activo cada vez) |
| **Ajuste del upstream** | Los tres configurados con `1024` conexiones keep-alive inactivas hacia el upstream y logs de acceso desactivados (`access_log off` en Nginx, `level ERROR` en Caddy) |
| **Línea base directa al upstream** | `159,692 req/s` (HTTP/1.1 texto plano, `0.324 ms` p50, `1.661 ms` p99, `0` errores) |

## Comparativa de proxy inverso HTTPS (HTTP/1.1 Keep-Alive)

64 conexiones TLS 1.3 persistentes y concurrentes enviando cabeceras estándar de navegador (`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`):

| Servidor y modo | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Memoria RSS | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **84,498** | 0.757 ms | 0.346 ms | 2.076 ms | 9.108 ms | 62.1 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, proxy puro) | **72,775** | 0.879 ms | 0.771 ms | 1.829 ms | **2.863 ms** | 59.3 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, WAF completo activo) | **70,052** | 0.913 ms | 0.790 ms | 1.923 ms | **3.040 ms** | 58.6 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, cookie válida) | **70,054** | 0.913 ms | 0.789 ms | 1.940 ms | **3.100 ms** | 58.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive ajustado) | **49,821** | 1.285 ms | 0.983 ms | 3.434 ms | 5.471 ms | 70.2 MiB | 0 |

## Comparativa de proxy inverso HTTPS (HTTP/2)

64 workers concurrentes multiplexados sobre 8 conexiones HTTP/2 TLS 1.3:

| Servidor y modo | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Memoria RSS | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **95,531** | 0.670 ms | 0.394 ms | 1.799 ms | 6.194 ms | 65.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, proxy puro) | **63,935** | 1.001 ms | 0.821 ms | 2.083 ms | **4.241 ms** | 55.4 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, cookie válida) | **62,994** | 1.016 ms | 0.836 ms | 2.166 ms | **4.203 ms** | 56.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, WAF completo activo) | **62,088** | 1.031 ms | 0.843 ms | 2.198 ms | **4.348 ms** | 56.5 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive ajustado) | **42,681** | 1.499 ms | 1.259 ms | 3.356 ms | 4.890 ms | 68.8 MiB | 0 |

## Bloqueo WAF en el borde (sondeo `/.env`)

Medición de sondeos rechazados en el borde de Gymbag (`403 Forbidden`) sin tráfico hacia el upstream:

| Escenario | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Ancho de banda | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Bloqueo en el borde de Gymbag (`/.env`, HTTPS / HTTP/1.1)** | **133,451** | 0.479 ms | 0.352 ms | 1.276 ms | 2.772 ms | 369.7 MiB/s | 0 |

## Tamaño del binario y consumo de memoria

| Servidor | Tamaño del ejecutable | Dependencias externas en tiempo de ejecución | RSS estacionario (bajo carga) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.2.0`** | **14.7 MB** (estático, UI y recursos incrustados) | Ninguna (`CGO_ENABLED=0`) | 55 – 59 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | Ninguna | 69 – 70 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 62 – 65 MiB (master + 10 workers) |

## Resumen

1. **Frente a Caddy**: Gymbag es alrededor de un **41–46% más rápido en HTTP/1.1** (`70.1k–72.8k` frente a `49.8k` RPS) y un **45–50% más rápido en HTTP/2** (`62.1k–63.9k` frente a `42.7k` RPS), con ~16–19% menos de memoria y un binario 3.3 veces más pequeño manteniendo el WAF activo.
2. **Frente a Nginx**: Nginx en C conserva el liderazgo de caudal bruto (`84.5k` / `95.5k` RPS). Gymbag alcanza el **83–86% del caudal HTTP/1.1 de Nginx** con menor latencia p99 de cola (`2.86–3.04 ms` frente a `9.11 ms` en HTTP/1.1; `4.20–4.35 ms` frente a `6.19 ms` en HTTP/2) y menor RSS total (`55–59 MiB` frente a `62–65 MiB` entre los 10 procesos worker de Nginx) mientras resuelve ACME, WAF y feeds de amenazas en un solo binario.
3. **Sobrecarga del WAF**: `verify 3` (coincidencia de rutas canónica e insensible a mayúsculas, validación básica, reglas predeterminadas, limitación de tasa `/64` con shards y coincidencia DFA para IA/sospechosos) añade solo ~3–4% de sobrecarga de caudal respecto a `protect off` (`70.1k` frente a `72.8k` RPS en HTTP/1.1).
4. **Descartes en el borde**: sondeos como `/.env` y `/wp-admin` se rechazan a **133,451 req/s** sobre TLS antes de tocar el backend.

## Microbenchmarks del WAF (`go test -bench`)

Ejecuta los benchmarks del motor WAF localmente con:

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Medido en Apple M4 (`darwin/arm64`, Go `1.27.0`):

| Benchmark | Tiempo / petición | Bytes / op | Asigns / op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (validación básica + bypass ACME) | **142.4 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (acierto en regla base de bloqueo) | **166.9 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (autorización HMAC en caché) | **1,039 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (inspección completa + DFA) | **1,724 ns/op** | 368 B/op | 3 allocs/op |

## Qué mantiene ligera la ruta crítica

- **Manejador HTTPS en una sola pasada**: resuelve ruta, IP del cliente, HSTS y actualización WebSocket una vez por petición sin clonar contextos vía `r.WithContext` ni asignar mapas intermedios.
- **DFA Aho-Corasick ASCII**: las firmas integradas de bots de IA, tokens de clientes sospechosos, patrones de ataque en query y reglas `user_agent` personalizadas se compilan en DFAs insensibles a mayúsculas (`O(len(input))`, sin pasar a minúsculas en cada petición).
- **Mapas exactos y globs simples**: las rutas exactas y los globs simples (`prefix*`, `*suffix`, `*sub*`) evitan evaluar expresiones regulares, y se omite decodificar la query cuando no contiene `%` ni `+`.
- **Limitador de tasa y caché de autorizaciones con 64 shards**: reduce la contención de bloqueos entre núcleos en contadores de tasa y búsquedas en caché de `(token, host, IP)`.
- **Upstreams preanalizados y buffers reutilizados**: los upstreams se analizan al cargar la configuración, los buffers de copia de `32 KiB` salen de `sync.Pool`, el transporte mantiene `1024` conexiones inactivas por host (`DisableCompression: true`) y el vaciado de streaming solo se activa para SSE o `Content-Length` desconocido.
- **Respuestas prerenderizadas y SNI atómico**: las plantillas HTML de desafío, páginas de rechazo, ETags de recursos y mapas de certificados SNI se intercambian mediante `atomic.Pointer`.

## Configuraciones de referencia usadas en este benchmark

::: code-group
```caddyfile [Gymbag (verify 3)]
{
    bind 127.0.0.1
    http_port 19081
    https_port 19446
    tls bench-cert.pem bench-key.pem
    auto_hosts off
    ip_security off
    ip_reputation off
    ai_ip_list off
}

localhost {
    reverse_proxy http://127.0.0.1:19080
    verify 3
    rate_limit 100000000 60
    verify_timeout 24h
}
```

```caddyfile [Caddy v2.11.9]
{
    admin off
    auto_https off
    log {
        level ERROR
    }
}

https://localhost:19444 {
    bind 127.0.0.1
    tls bench-cert.pem bench-key.pem
    reverse_proxy 127.0.0.1:19080 {
        transport http {
            keepalive_idle_conns 4096
            keepalive_idle_conns_per_host 1024
        }
    }
}
```

```nginx [Nginx 1.31.8]
worker_processes auto;
events { worker_connections 4096; }

http {
    access_log off;
    sendfile on;
    tcp_nopush on;
    tcp_nodelay on;
    keepalive_requests 100000;

    upstream backend {
        server 127.0.0.1:19080;
        keepalive 1024;
    }

    server {
        listen 127.0.0.1:19443 ssl;
        http2 on;
        server_name localhost;
        ssl_certificate     bench-cert.pem;
        ssl_certificate_key bench-key.pem;
        ssl_protocols       TLSv1.2 TLSv1.3;
        ssl_session_cache   shared:SSL:10m;

        location / {
            proxy_pass http://backend;
            proxy_http_version 1.1;
            proxy_set_header Connection "";
            proxy_set_header Host $host;
            proxy_set_header X-Forwarded-For $remote_addr;
            proxy_set_header X-Real-IP $remote_addr;
            proxy_set_header X-Forwarded-Proto https;
        }
    }
}
```
:::
