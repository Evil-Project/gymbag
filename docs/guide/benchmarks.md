# Benchmarks & Performance

These numbers measure how much overhead Gymbag adds with the WAF, default block rules, and AI/suspicion detection turned on versus acting as a plain TLS reverse proxy.

## Test Environment & Methodology

All runs ran on the same machine under identical settings, terminating TLS 1.3 with the **same ECDSA P-256 certificate** and proxying to the **same Go HTTP/1.1 upstream server** returning a `1 KiB` (`1024`-byte) body:

| Parameter | Value |
| :--- | :--- |
| **Hardware** | Apple M4 (10-core CPU, 16 GiB RAM) |
| **OS / Runtime** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.0` |
| **Proxies Tested** | **Gymbag** `v0.2.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **Concurrency** | `64` concurrent workers (`8` multiplexed TCP connections for HTTP/2) |
| **Window** | `2s` warmup + `8s` measured per scenario (one server running at a time) |
| **Upstream Tuning** | All three configured with `1024` idle upstream keep-alive connections and access logs off (`access_log off` on Nginx, `level ERROR` on Caddy) |
| **Direct Upstream Baseline** | `159,692 req/s` (HTTP/1.1 plaintext, `0.324 ms` p50, `1.661 ms` p99, `0` errors) |

## HTTPS Reverse Proxy Comparison (HTTP/1.1 Keep-Alive)

64 concurrent persistent TLS 1.3 connections sending standard browser headers (`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`):

| Server & Mode | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | RSS Memory | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **84,498** | 0.757 ms | 0.346 ms | 2.076 ms | 9.108 ms | 62.1 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, pure proxy) | **72,775** | 0.879 ms | 0.771 ms | 1.829 ms | **2.863 ms** | 59.3 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, full WAF active) | **70,052** | 0.913 ms | 0.790 ms | 1.923 ms | **3.040 ms** | 58.6 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, cleared cookie) | **70,054** | 0.913 ms | 0.789 ms | 1.940 ms | **3.100 ms** | 58.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, tuned keep-alive) | **49,821** | 1.285 ms | 0.983 ms | 3.434 ms | 5.471 ms | 70.2 MiB | 0 |

## HTTPS Reverse Proxy Comparison (HTTP/2)

64 concurrent workers multiplexed over 8 HTTP/2 TLS 1.3 connections:

| Server & Mode | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | RSS Memory | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **95,531** | 0.670 ms | 0.394 ms | 1.799 ms | 6.194 ms | 65.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, pure proxy) | **63,935** | 1.001 ms | 0.821 ms | 2.083 ms | **4.241 ms** | 55.4 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, cleared cookie) | **62,994** | 1.016 ms | 0.836 ms | 2.166 ms | **4.203 ms** | 56.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, full WAF active) | **62,088** | 1.031 ms | 0.843 ms | 2.198 ms | **4.348 ms** | 56.5 MiB | 0 |
| **Caddy `v2.11.9`** (Go, tuned keep-alive) | **42,681** | 1.499 ms | 1.259 ms | 3.356 ms | 4.890 ms | 68.8 MiB | 0 |

## Edge WAF Blocking (`/.env` Probe)

Measuring blocked probes rejected at the Gymbag edge (`403 Forbidden`) with zero upstream traffic:

| Scenario | Throughput (RPS) | Avg Latency | p50 | p95 | p99 | Bandwidth | Errors |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag Edge Block (`/.env`, HTTPS / HTTP/1.1)** | **133,451** | 0.479 ms | 0.352 ms | 1.276 ms | 2.772 ms | 369.7 MiB/s | 0 |

## Binary Size & Memory Footprint

| Server | Executable Size | External Runtime Deps | Steady-State RSS (Under Load) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.2.0`** | **14.7 MB** (static, embedded UI & assets) | None (`CGO_ENABLED=0`) | 55 – 59 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | None | 69 – 70 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 62 – 65 MiB (master + 10 workers) |

## Summary

1. **vs Caddy**: Gymbag is roughly **41–46% faster on HTTP/1.1** (`70.1k–72.8k` vs `49.8k` RPS) and **45–50% faster on HTTP/2** (`62.1k–63.9k` vs `42.7k` RPS), with ~16–19% lower memory and a 3.3x smaller binary while running the WAF.
2. **vs Nginx**: Nginx in C still holds the raw throughput lead (`84.5k` / `95.5k` RPS). Gymbag reaches **83–86% of Nginx's HTTP/1.1 throughput** with lower tail p99 latency (`2.86–3.04 ms` vs `9.11 ms` on HTTP/1.1; `4.20–4.35 ms` vs `6.19 ms` on HTTP/2) and lower total RSS (`55–59 MiB` vs `62–65 MiB` across Nginx's 10 worker processes) while terminating ACME, WAF, and threat feeds in one binary.
3. **WAF overhead**: `verify 3` (canonical/case-insensitive path matching, shape checks, default rules, sharded `/64` rate limiting, and AI/suspicion DFA matching) adds only ~3–4% throughput overhead compared to `protect off` (`70.1k` vs `72.8k` RPS on HTTP/1.1).
4. **Edge drops**: Probes like `/.env` and `/wp-admin` are rejected at **133,451 req/s** over TLS before touching your backend.

## WAF Microbenchmarks (`go test -bench`)

Run the WAF engine benchmarks locally with:

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Measured on Apple M4 (`darwin/arm64`, Go `1.27.0`):

| Benchmark | Time / Request | Bytes / Op | Allocs / Op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (shape check + ACME bypass) | **142.4 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (default block rule hit) | **166.9 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (cached HMAC clearance) | **1,039 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (full inspection + DFA) | **1,724 ns/op** | 368 B/op | 3 allocs/op |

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
