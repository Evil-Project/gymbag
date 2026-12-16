# 性能基准测试（对比 Caddy 与 Nginx）

这组数据测试了 Gymbag 在启用 WAF、默认拦截规则和 AI/可疑流量检测的情况下，相对于纯 TLS 反向代理额外增加了多少开销。

## 测试环境与方法

所有测试都在同一台机器的相同参数下完成：使用**同一张 ECDSA P-256 证书**终结 TLS 1.3，后端代理到**同一个返回 `1 KiB`（`1024` 字节）响应体的 Go HTTP/1.1 上游服务**：

| 参数 | 配置 |
| :--- | :--- |
| **硬件** | Apple M4（10 核 CPU，16 GiB 内存） |
| **系统 / 运行时** | macOS 26.6.1（`darwin/arm64`），Go `1.27.5` |
| **参测代理** | **Gymbag** `v0.3.0`、**Caddy** `v2.11.9`、**Nginx** `1.31.8` |
| **并发** | `64` 个并发协程（HTTP/2 使用 `8` 条多路复用 TCP 连接） |
| **测试窗口** | 每个场景 `2s` 预热 + `8s` 正式采集（同一时间仅运行一个服务） |
| **上游连接池调优** | 三款代理均设为 `1024` 个空闲上游长连接并关闭访问日志（Nginx `access_log off`，Caddy `level ERROR`） |
| **直连上游基准** | `151,909 req/s`（明文 HTTP/1.1，`0.330 ms` p50，`1.954 ms` p99，`0` 错误） |

每个场景运行一次，在测量开始 6 秒后记录 RSS。测试 `verify 0` 时，客户端发送了使用服务器测试密钥签名的有效 `waf_clearance` Cookie。

## HTTPS 反向代理对比（HTTP/1.1 长连接）

64 条并发 TLS 1.3 长连接，发送常规浏览器请求头（`User-Agent`、`Accept`、`Accept-Language`、`Sec-Fetch-Mode`）：

| 服务与模式 | 吞吐量 (RPS) | 平均延迟 | p50 | p95 | p99 | RSS 内存 | 错误数 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **78,220** | 0.817 ms | 0.422 ms | 2.634 ms | 7.252 ms | 47.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`，纯代理) | **72,694** | 0.880 ms | 0.759 ms | 1.823 ms | 3.004 ms | 60.5 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`，全量 WAF 开启) | **60,271** | 1.061 ms | 0.869 ms | 2.341 ms | 4.261 ms | 58.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`，已放行 Cookie) | **58,656** | 1.090 ms | 0.869 ms | 2.492 ms | 4.608 ms | 55.9 MiB | 0 |
| **Caddy `v2.11.9`** (Go，keep-alive 调优) | **51,433** | 1.244 ms | 0.909 ms | 3.435 ms | 5.773 ms | 71.9 MiB | 0 |

## HTTPS 反向代理对比（HTTP/2）

64 个并发协程复用到 8 条 HTTP/2 TLS 1.3 连接：

| 服务与模式 | 吞吐量 (RPS) | 平均延迟 | p50 | p95 | p99 | RSS 内存 | 错误数 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **98,825** | 0.647 ms | 0.469 ms | 1.494 ms | 3.356 ms | 46.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`，纯代理) | **58,544** | 1.092 ms | 0.844 ms | 2.459 ms | 5.312 ms | 55.8 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`，已放行 Cookie) | **55,392** | 1.155 ms | 0.909 ms | 2.643 ms | 5.474 ms | 56.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`，全量 WAF 开启) | **51,299** | 1.246 ms | 0.912 ms | 2.858 ms | 6.689 ms | 53.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go，keep-alive 调优) | **37,648** | 1.699 ms | 1.330 ms | 4.002 ms | 6.928 ms | 67.3 MiB | 0 |

## 边缘 WAF 拦截（`/.env` 探测）

测量恶意探测直接在 Gymbag 边缘返回 `403 Forbidden`、完全不穿透到上游时的吞吐：

| 场景 | 吞吐量 (RPS) | 平均延迟 | p50 | p95 | p99 | 带宽 | 错误数 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag 边缘拦截（`/.env`, HTTPS / HTTP/1.1）** | **112,761** | 0.567 ms | 0.403 ms | 1.537 ms | 3.384 ms | 295.2 MiB/s | 0 |

## 二进制体积与内存占用

| 服务 | 可执行文件体积 | 外部运行时依赖 | 稳态 RSS 内存（负载下） |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.3.0`** | **14.9 MB**（静态编译，含内嵌 UI 与图片） | 无（`CGO_ENABLED=0`） | 53.0–60.5 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | 无 | 67.3–71.9 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4、PCRE2、libc | 46.3–47.7 MiB（master + 10 个 worker） |

## 结论

本次测试中，`verify 3` 在 HTTP/1.1 和 HTTP/2 下的吞吐量分别为 **60,271 req/s** 和 **51,299 req/s**，比 `protect off` 分别低 17% 和 12%。Gymbag 以 **112,761 req/s** 的速率拦截 `/.env` 请求（p50 为 0.403 ms），上游未收到任何此类请求。

## WAF 微基准测试（`go test -bench`）

在本地运行以下命令复测 WAF 引擎耗时：

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Apple M4（`darwin/arm64`，Go `1.27.5`）实测结果：

| 基准项 | 耗时 / 请求 | 内存 / 次 | 分配次数 / 次 |
| :--- | ---: | ---: | ---: |
| `ProtectOff`（格式检查 + ACME 放行） | **144.1 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv`（命中默认拦截规则） | **191.2 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie`（命中分片 HMAC 缓存） | **1,104 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough`（完整检查 + DFA） | **1,837 ns/op** | 368 B/op | 3 allocs/op |

## 热路径保持精简的设计

- **单遍 HTTPS 处理器**：单次解析路由、客户端 IP、HSTS 和 WebSocket 升级状态，不做 `r.WithContext` 克隆，也不生成中间态 map。
- **ASCII Aho-Corasick DFA**：内置 AI 爬虫签名、可疑客户端标记、查询攻击特征与自定义 `user_agent` 规则统一编译成大小写不敏感 DFA（`O(len(input))`，无需每请求转小写）。
- **精确哈希与简单通配符匹配**：精确路径和简单通配符（`prefix*`、`*suffix`、`*sub*`）绕过正则引擎；查询串中没有 `%` 或 `+` 时直接跳过 URL 解码。
- **64 分片限流器与放行缓存**：避免限流计数和已验证 `(token, host, IP)` 缓存查找时的跨核锁竞争。
- **预解析上游与缓冲池**：加载配置时即完成上游 URL 解析；`32 KiB` 拷贝缓冲区从 `sync.Pool` 获取；Transport 为每台主机池化 `1024` 个空闲连接（`DisableCompression: true`）；仅在 SSE 或未知 `Content-Length` 时触发流式 Flush。
- **预渲染响应与原子 SNI**：质询页 HTML 模板、拒绝页面、静态资源 ETag 以及 SNI 证书映射均通过 `atomic.Pointer` 替换。

## 本次测试使用的参考配置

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
