# Benchmarks y Rendimiento

Estas cifras miden cuánta sobrecarga añade Gymbag con el WAF, las reglas base de bloqueo y la detección de IA/tráfico sospechoso activados frente a operar como un proxy inverso TLS plano.

## Entorno de pruebas y metodología

Todas las pruebas se ejecutaron en la misma máquina bajo ajustes idénticos, terminando TLS 1.3 con el **mismo certificado ECDSA P-256** y haciendo proxy hacia el **mismo servidor upstream HTTP/1.1 en Go** que devuelve un cuerpo de `1 KiB` (`1024` bytes):

| Parámetro | Valor |
| :--- | :--- |
| **Hardware** | Apple M4 (CPU de 10 núcleos, 16 GiB RAM) |
| **SO / Runtime** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.5` |
| **Proxies probados** | **Gymbag** `v0.3.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **Concurrencia** | `64` workers concurrentes (`8` conexiones TCP multiplexadas para HTTP/2) |
| **Ventana** | `2s` de calentamiento + `8s` de medición por escenario (un servidor activo cada vez) |
| **Ajuste del upstream** | Los tres configurados con `1024` conexiones keep-alive inactivas hacia el upstream y logs de acceso desactivados (`access_log off` en Nginx, `level ERROR` en Caddy) |
| **Línea base directa al upstream** | `151,909 req/s` (HTTP/1.1 texto plano, `0.330 ms` p50, `1.954 ms` p99, `0` errores) |

Cada escenario se ejecutó una vez. Se midió la RSS a los seis segundos de iniciar la medición. Para `verify 0`, el cliente envió una cookie `waf_clearance` válida firmada con el secreto de prueba del servidor.

## Comparativa de proxy inverso HTTPS (HTTP/1.1 Keep-Alive)

64 conexiones TLS 1.3 persistentes y concurrentes enviando cabeceras estándar de navegador (`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`):

| Servidor y modo | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Memoria RSS | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **78,220** | 0.817 ms | 0.422 ms | 2.634 ms | 7.252 ms | 47.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, proxy puro) | **72,694** | 0.880 ms | 0.759 ms | 1.823 ms | 3.004 ms | 60.5 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, WAF completo activo) | **60,271** | 1.061 ms | 0.869 ms | 2.341 ms | 4.261 ms | 58.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, cookie válida) | **58,656** | 1.090 ms | 0.869 ms | 2.492 ms | 4.608 ms | 55.9 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive ajustado) | **51,433** | 1.244 ms | 0.909 ms | 3.435 ms | 5.773 ms | 71.9 MiB | 0 |

## Comparativa de proxy inverso HTTPS (HTTP/2)

64 workers concurrentes multiplexados sobre 8 conexiones HTTP/2 TLS 1.3:

| Servidor y modo | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Memoria RSS | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **98,825** | 0.647 ms | 0.469 ms | 1.494 ms | 3.356 ms | 46.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, proxy puro) | **58,544** | 1.092 ms | 0.844 ms | 2.459 ms | 5.312 ms | 55.8 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, cookie válida) | **55,392** | 1.155 ms | 0.909 ms | 2.643 ms | 5.474 ms | 56.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, WAF completo activo) | **51,299** | 1.246 ms | 0.912 ms | 2.858 ms | 6.689 ms | 53.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive ajustado) | **37,648** | 1.699 ms | 1.330 ms | 4.002 ms | 6.928 ms | 67.3 MiB | 0 |

## Bloqueo WAF en el borde (sondeo `/.env`)

Medición de sondeos rechazados en el borde de Gymbag (`403 Forbidden`) sin tráfico hacia el upstream:

| Escenario | Caudal (RPS) | Latencia media | p50 | p95 | p99 | Ancho de banda | Errores |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Bloqueo en el borde de Gymbag (`/.env`, HTTPS / HTTP/1.1)** | **112,761** | 0.567 ms | 0.403 ms | 1.537 ms | 3.384 ms | 295.2 MiB/s | 0 |

## Tamaño del binario y consumo de memoria

| Servidor | Tamaño del ejecutable | Dependencias externas en tiempo de ejecución | RSS estacionario (bajo carga) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.3.0`** | **14.9 MB** (estático, UI y recursos incrustados) | Ninguna (`CGO_ENABLED=0`) | 53.0–60.5 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | Ninguna | 67.3–71.9 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 46.3–47.7 MiB (master + 10 workers) |

## Resumen

Con `verify 3`, Gymbag procesó **60,271 req/s** en HTTP/1.1 y **51,299 req/s** en HTTP/2, un 17% y un 12% menos que con `protect off` en esta prueba. Rechazó las solicitudes a `/.env` a **112,761 req/s** (p50 de 0.403 ms). Ninguna llegó al servidor de origen.

## Microbenchmarks del WAF (`go test -bench`)

Ejecuta los benchmarks del motor WAF localmente con:

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Medido en Apple M4 (`darwin/arm64`, Go `1.27.5`):

| Benchmark | Tiempo / petición | Bytes / op | Asigns / op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (validación básica + bypass ACME) | **144.1 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (acierto en regla base de bloqueo) | **191.2 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (autorización HMAC en caché) | **1,104 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (inspección completa + DFA) | **1,837 ns/op** | 368 B/op | 3 allocs/op |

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
    admin off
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
