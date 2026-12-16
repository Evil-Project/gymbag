# Benchmarks & Performance

These numbers measure how much overhead Gymbag adds with the WAF, default block rules, and AI/suspicion detection turned on versus acting as a plain TLS reverse proxy.

## Test Environment & Methodology

All runs ran on the same machine under identical settings, terminating TLS 1.3 with the **same ECDSA P-256 certificate** and proxying to the **same Go HTTP/1.1 upstream server** returning a `1 KiB` (`1024`-byte) body:

| Parameter | Value |
| :--- | :--- |
| **Hardware** | Apple M4 (10-core CPU, 16 GiB RAM) |
| **OS / Runtime** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.5` |
| **Proxies Tested** | **Gymbag** `v0.3.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **Concurrency** | `64` concurrent workers (`8` multiplexed TCP connections for HTTP/2) |
| **Window** | `2s` warmup + `8s` measured per scenario (one server running at a time) |
| **Upstream Tuning** | All three configured with `1024` idle upstream keep-alive connections and access logs off (`access_log off` on Nginx, `level ERROR` on Caddy) |
| **Direct Upstream Baseline** | `151,909 req/s` (HTTP/1.1 plaintext, `0.330 ms` p50, `1.954 ms` p99, `0` errors) |

Each scenario ran once. RSS was sampled six seconds into the measurement window. For `verify 0`, the client sent a valid `waf_clearance` cookie signed with the server’s test secret.

## HTTPS Reverse Proxy Comparison (HTTP/1.1 Keep-Alive)

64 concurrent persistent TLS 1.3 connections sending standard browser headers (`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`):

| Server & Mode | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | RSS Memory | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **78,220** | 0.817 ms | 0.422 ms | 2.634 ms | 7.252 ms | 47.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, pure proxy) | **72,694** | 0.880 ms | 0.759 ms | 1.823 ms | 3.004 ms | 60.5 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, full WAF active) | **60,271** | 1.061 ms | 0.869 ms | 2.341 ms | 4.261 ms | 58.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, cleared cookie) | **58,656** | 1.090 ms | 0.869 ms | 2.492 ms | 4.608 ms | 55.9 MiB | 0 |
| **Caddy `v2.11.9`** (Go, tuned keep-alive) | **51,433** | 1.244 ms | 0.909 ms | 3.435 ms | 5.773 ms | 71.9 MiB | 0 |

## HTTPS Reverse Proxy Comparison (HTTP/2)

64 concurrent workers multiplexed over 8 HTTP/2 TLS 1.3 connections:

| Server & Mode | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | RSS Memory | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **98,825** | 0.647 ms | 0.469 ms | 1.494 ms | 3.356 ms | 46.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, pure proxy) | **58,544** | 1.092 ms | 0.844 ms | 2.459 ms | 5.312 ms | 55.8 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, cleared cookie) | **55,392** | 1.155 ms | 0.909 ms | 2.643 ms | 5.474 ms | 56.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, full WAF active) | **51,299** | 1.246 ms | 0.912 ms | 2.858 ms | 6.689 ms | 53.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, tuned keep-alive) | **37,648** | 1.699 ms | 1.330 ms | 4.002 ms | 6.928 ms | 67.3 MiB | 0 |

## Edge WAF Blocking (`/.env` Probe)

Measuring blocked probes rejected at the Gymbag edge (`403 Forbidden`) with zero upstream traffic:

| Scenario | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | Bandwidth | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag Edge Block (`/.env`, HTTPS / HTTP/1.1)** | **112,761** | 0.567 ms | 0.403 ms | 1.537 ms | 3.384 ms | 295.2 MiB/s | 0 |

## Binary Size & Memory Footprint

| Server | Executable Size | External Runtime Deps | Steady-State RSS (Under Load) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.3.0`** | **14.9 MB** (static, embedded UI & assets) | None (`CGO_ENABLED=0`) | 53.0–60.5 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | None | 67.3–71.9 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 46.3–47.7 MiB (master + 10 workers) |

## Summary

With `verify 3`, Gymbag handled **60,271 req/s** over HTTP/1.1 and **51,299 req/s** over HTTP/2. That was 17% and 12% below `protect off` in this run. Gymbag rejected `/.env` requests at **112,761 req/s** (0.403 ms p50). The upstream received none.

## WAF Microbenchmarks (`go test -bench`)

Run the WAF engine benchmarks locally with:

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Measured on Apple M4 (`darwin/arm64`, Go `1.27.5`):

| Benchmark | Time / Request | Bytes / Op | Allocs / Op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (shape check + ACME bypass) | **144.1 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (default block rule hit) | **191.2 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (cached HMAC clearance) | **1,104 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (full inspection + DFA) | **1,837 ns/op** | 368 B/op | 3 allocs/op |

## What Keeps the Hot Path Small

- **Single-pass HTTPS handler**: Resolves route, client IP, HSTS, and WebSocket upgrade state once per request without `r.WithContext` cloning or intermediate map allocations.
- **ASCII Aho-Corasick DFA**: Built-in AI bot signatures, suspicious client tokens, query attack patterns, and custom `user_agent` rules compile into case-insensitive DFAs (`O(len(input))`, no per-request lowercasing).
- **Exact maps & simple glob matching**: Exact paths and simple globs (`prefix*`, `*suffix`, `*sub*`) skip regex evaluation, and query unescaping is skipped when there is no `%` or `+`.
- **64-shard rate limiter & clearance cache**: Avoids cross-core lock contention on rate counters and verified `(token, host, IP)` cache lookups.
- **Pre-parsed upstreams & pooled buffers**: Upstreams are parsed on config load, `32 KiB` proxy copy buffers come from `sync.Pool`, transport pools `1024` idle connections per host (`DisableCompression: true`), and streaming flush only activates for SSE/unknown `Content-Length`.
- **Pre-rendered responses & atomic SNI**: Challenge HTML templates, rejection pages, asset ETags, and SNI cert maps are swapped via `atomic.Pointer`.

## Reference Configs Used in This Benchmark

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
