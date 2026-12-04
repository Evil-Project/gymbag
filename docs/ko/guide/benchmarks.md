# 벤치마크 및 성능

WAF, 기본 차단 규칙, AI/의심 탐지를 켠 상태와 순수 TLS 리버스 프록시로 동작할 때 Gymbag이 추가하는 오버헤드를 측정한 결과입니다.

## 테스트 환경 및 측정 방법

모든 테스트는 같은 머신과 동일 조건에서 **동일한 ECDSA P-256 인증서**로 TLS 1.3을 종단하고, `1 KiB`(`1024`바이트) 본문을 반환하는 **동일한 Go HTTP/1.1 업스트림 서버**로 프록시하며 측정했습니다.

| 항목 | 값 |
| :--- | :--- |
| **하드웨어** | Apple M4 (10코어 CPU, 16 GiB RAM) |
| **OS / 런타임** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.0` |
| **테스트 대상** | **Gymbag** `v0.2.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **동시성** | 동시 워커 `64`개 (HTTP/2는 다중화된 TCP 연결 `8`개) |
| **측정 구간** | 시나리오별 `2s` 워밍업 + `8s` 측정 (한 번에 하나의 서버만 실행) |
| **업스트림 튜닝** | 세 서버 모두 유휴 업스트림 keep-alive 연결 `1024`개 설정 및 액세스 로그 비활성화 (Nginx `access_log off`, Caddy `level ERROR`) |
| **직접 업스트림 기준** | `159,692 req/s` (평문 HTTP/1.1, p50 `0.324 ms`, p99 `1.661 ms`, 오류 `0`) |

## HTTPS 리버스 프록시 비교 (HTTP/1.1 Keep-Alive)

표준 브라우저 헤더(`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`)를 보내는 64개 동시 지속 TLS 1.3 연결 기준입니다.

| 서버 및 모드 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | RSS 메모리 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **84,498** | 0.757 ms | 0.346 ms | 2.076 ms | 9.108 ms | 62.1 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, 순수 프록시) | **72,775** | 0.879 ms | 0.771 ms | 1.829 ms | **2.863 ms** | 59.3 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, 전체 WAF 활성) | **70,052** | 0.913 ms | 0.790 ms | 1.923 ms | **3.040 ms** | 58.6 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, 쿠키 통과) | **70,054** | 0.913 ms | 0.789 ms | 1.940 ms | **3.100 ms** | 58.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 튜닝) | **49,821** | 1.285 ms | 0.983 ms | 3.434 ms | 5.471 ms | 70.2 MiB | 0 |

## HTTPS 리버스 프록시 비교 (HTTP/2)

8개의 HTTP/2 TLS 1.3 연결에 64개 워커를 다중화해 측정했습니다.

| 서버 및 모드 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | RSS 메모리 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **95,531** | 0.670 ms | 0.394 ms | 1.799 ms | 6.194 ms | 65.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`protect off`, 순수 프록시) | **63,935** | 1.001 ms | 0.821 ms | 2.083 ms | **4.241 ms** | 55.4 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 0`, 쿠키 통과) | **62,994** | 1.016 ms | 0.836 ms | 2.166 ms | **4.203 ms** | 56.0 MiB | 0 |
| **Gymbag `v0.2.0`** (`verify 3`, 전체 WAF 활성) | **62,088** | 1.031 ms | 0.843 ms | 2.198 ms | **4.348 ms** | 56.5 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 튜닝) | **42,681** | 1.499 ms | 1.259 ms | 3.356 ms | 4.890 ms | 68.8 MiB | 0 |

## 엣지 WAF 차단 (`/.env` 프로브)

업스트림 트래픽 없이 Gymbag 엣지에서 프로브를 즉시 차단(`403 Forbidden`)할 때의 측정치입니다.

| 시나리오 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | 대역폭 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag 엣지 차단 (`/.env`, HTTPS / HTTP/1.1)** | **133,451** | 0.479 ms | 0.352 ms | 1.276 ms | 2.772 ms | 369.7 MiB/s | 0 |

## 바이너리 크기 및 메모리 사용량

| 서버 | 실행 파일 크기 | 외부 런타임 의존성 | 정상 상태 RSS (부하 시) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.2.0`** | **14.7 MB** (정적, 내장 UI 및 에셋 포함) | 없음 (`CGO_ENABLED=0`) | 55 – 59 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | 없음 | 69 – 70 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 62 – 65 MiB (master + 10 workers) |

## 요약

1. **Caddy 대비**: Gymbag은 WAF를 실행하면서도 **HTTP/1.1에서 약 41–46%(`70.1k–72.8k` vs `49.8k` RPS)**, **HTTP/2에서 45–50%(`62.1k–63.9k` vs `42.7k` RPS)** 더 빠르며 메모리는 약 16–19% 적게, 바이너리는 3.3배 작게 유지합니다.
2. **Nginx 대비**: C로 작성된 Nginx가 순수 처리량(`84.5k` / `95.5k` RPS)에서는 여전히 앞섭니다. Gymbag은 **Nginx HTTP/1.1 처리량의 83–86%**를 내면서 꼬리 p99 지연(HTTP/1.1 `2.86–3.04 ms` vs `9.11 ms`; HTTP/2 `4.20–4.35 ms` vs `6.19 ms`)과 총 RSS(`55–59 MiB` vs Nginx 10개 워커 프로세스 합산 `62–65 MiB`)는 더 낮고, 단일 바이너리 안에서 ACME, WAF, 위협 피드를 함께 처리합니다.
3. **WAF 오버헤드**: `verify 3`(정규화·대소문자 무관 경로 매칭, 형태 검사, 기본 규칙, 샤드 `/64` 속도 제한, AI/의심 DFA 매칭)은 `protect off` 대비 약 3–4%의 처리량 오버헤드만 추가합니다(HTTP/1.1 기준 `70.1k` vs `72.8k` RPS).
4. **엣지 차단**: `/.env`, `/wp-admin` 같은 프로브는 백엔드에 닿기 전에 TLS 엣지에서 **133,451 req/s**로 거절됩니다.

## WAF 마이크로벤치마크 (`go test -bench`)

로컬에서 WAF 엔진 벤치마크를 실행하려면 다음 명령을 씁니다.

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Apple M4(`darwin/arm64`, Go `1.27.0`) 측정 결과입니다.

| 벤치마크 | 시간 / 요청 | 바이트 / Op | 할당 횟수 / Op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (형태 검사 + ACME 우회) | **142.4 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (기본 차단 규칙 일치) | **166.9 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (캐시된 HMAC 클리어런스) | **1,039 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (전체 검사 + DFA) | **1,724 ns/op** | 368 B/op | 3 allocs/op |

## 핫 패스를 가볍게 유지하는 구조

- **단일 패스 HTTPS 핸들러**: 요청당 라우트, 클라이언트 IP, HSTS, WebSocket 업그레이드 상태를 한 번만 해석해 `r.WithContext` 복제나 중간 맵 할당을 만들지 않습니다.
- **ASCII Aho-Corasick DFA**: 내장 AI 봇 시그니처, 의심 클라이언트 토큰, 쿼리 공격 패턴, 사용자 지정 `user_agent` 규칙을 대소문자 무관 DFA(`O(len(input))`)로 컴파일해 요청마다 소문자로 변환하지 않습니다.
- **정확 일치 맵 & 단순 글롭 매칭**: 정확한 경로와 단순 글롭(`prefix*`, `*suffix`, `*sub*`)은 정규식 엔진을 건너뛰며, `%`나 `+`가 없으면 쿼리 언이스케이프도 건너뜁니다.
- **64-샤드 속도 제한기 & 클리어런스 캐시**: 요청 카운터와 인증된 `(token, host, IP)` 캐시 조회 시 코어 간 락 경합을 피합니다.
- **사전 파싱된 업스트림 & 버퍼 풀**: 설정 로드 시 업스트림을 미리 파싱하고 `32 KiB` 프록시 복사 버퍼를 `sync.Pool`에서 재사용합니다. 트랜스포트는 호스트당 `1024`개 유휴 연결(`DisableCompression: true`)을 풀링하며, 스트리밍 플러시는 SSE나 `Content-Length`를 알 수 없는 경우에만 켭니다.
- **사전 렌더링 응답 & 원자적 SNI**: 챌린지 HTML 템플릿, 거부 페이지, 에셋 ETag, SNI 인증서 맵은 `atomic.Pointer`로 교체합니다.

## 이 벤치마크에 사용한 참조 설정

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
