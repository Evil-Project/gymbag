# 벤치마크 및 성능

WAF, 기본 차단 규칙, AI/의심 탐지를 켠 상태와 순수 TLS 리버스 프록시로 동작할 때 Gymbag이 추가하는 오버헤드를 측정한 결과입니다.

## 테스트 환경 및 측정 방법

모든 테스트는 같은 머신과 동일 조건에서 **동일한 ECDSA P-256 인증서**로 TLS 1.3을 종단하고, `1 KiB`(`1024`바이트) 본문을 반환하는 **동일한 Go HTTP/1.1 업스트림 서버**로 프록시하며 측정했습니다.

| 항목 | 값 |
| :--- | :--- |
| **하드웨어** | Apple M4 (10코어 CPU, 16 GiB RAM) |
| **OS / 런타임** | macOS 26.6.1 (`darwin/arm64`), Go `1.27.5` |
| **테스트 대상** | **Gymbag** `v0.3.0`, **Caddy** `v2.11.9`, **Nginx** `1.31.8` |
| **동시성** | 동시 워커 `64`개 (HTTP/2는 다중화된 TCP 연결 `8`개) |
| **측정 구간** | 시나리오별 `2s` 워밍업 + `8s` 측정 (한 번에 하나의 서버만 실행) |
| **업스트림 튜닝** | 세 서버 모두 유휴 업스트림 keep-alive 연결 `1024`개 설정 및 액세스 로그 비활성화 (Nginx `access_log off`, Caddy `level ERROR`) |
| **직접 업스트림 기준** | `151,909 req/s` (평문 HTTP/1.1, p50 `0.330 ms`, p99 `1.954 ms`, 오류 `0`) |

각 시나리오를 한 번씩 실행하고 측정 시작 6초 후에 RSS를 기록했습니다. `verify 0`에서는 서버의 테스트용 비밀 키로 서명한 유효한 `waf_clearance` 쿠키를 전송했습니다.

## HTTPS 리버스 프록시 비교 (HTTP/1.1 Keep-Alive)

표준 브라우저 헤더(`User-Agent`, `Accept`, `Accept-Language`, `Sec-Fetch-Mode`)를 보내는 64개 동시 지속 TLS 1.3 연결 기준입니다.

| 서버 및 모드 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | RSS 메모리 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **78,220** | 0.817 ms | 0.422 ms | 2.634 ms | 7.252 ms | 47.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, 순수 프록시) | **72,694** | 0.880 ms | 0.759 ms | 1.823 ms | 3.004 ms | 60.5 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, 전체 WAF 활성) | **60,271** | 1.061 ms | 0.869 ms | 2.341 ms | 4.261 ms | 58.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, 쿠키 통과) | **58,656** | 1.090 ms | 0.869 ms | 2.492 ms | 4.608 ms | 55.9 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 튜닝) | **51,433** | 1.244 ms | 0.909 ms | 3.435 ms | 5.773 ms | 71.9 MiB | 0 |

## HTTPS 리버스 프록시 비교 (HTTP/2)

8개의 HTTP/2 TLS 1.3 연결에 64개 워커를 다중화해 측정했습니다.

| 서버 및 모드 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | RSS 메모리 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Nginx `1.31.8`** (C, `worker_processes auto`) | **98,825** | 0.647 ms | 0.469 ms | 1.494 ms | 3.356 ms | 46.3 MiB | 0 |
| **Gymbag `v0.3.0`** (`protect off`, 순수 프록시) | **58,544** | 1.092 ms | 0.844 ms | 2.459 ms | 5.312 ms | 55.8 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 0`, 쿠키 통과) | **55,392** | 1.155 ms | 0.909 ms | 2.643 ms | 5.474 ms | 56.7 MiB | 0 |
| **Gymbag `v0.3.0`** (`verify 3`, 전체 WAF 활성) | **51,299** | 1.246 ms | 0.912 ms | 2.858 ms | 6.689 ms | 53.0 MiB | 0 |
| **Caddy `v2.11.9`** (Go, keep-alive 튜닝) | **37,648** | 1.699 ms | 1.330 ms | 4.002 ms | 6.928 ms | 67.3 MiB | 0 |

## 엣지 WAF 차단 (`/.env` 프로브)

업스트림 트래픽 없이 Gymbag 엣지에서 프로브를 즉시 차단(`403 Forbidden`)할 때의 측정치입니다.

| 시나리오 | 처리량 (RPS) | 평균 지연 | p50 | p95 | p99 | 대역폭 | 오류 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Gymbag 엣지 차단 (`/.env`, HTTPS / HTTP/1.1)** | **112,761** | 0.567 ms | 0.403 ms | 1.537 ms | 3.384 ms | 295.2 MiB/s | 0 |

## 바이너리 크기 및 메모리 사용량

| 서버 | 실행 파일 크기 | 외부 런타임 의존성 | 정상 상태 RSS (부하 시) |
| :--- | ---: | :--- | ---: |
| **Gymbag `v0.3.0`** | **14.9 MB** (정적, 내장 UI 및 에셋 포함) | 없음 (`CGO_ENABLED=0`) | 53.0–60.5 MiB |
| **Caddy `v2.11.9`** | 49.0 MB | 없음 | 67.3–71.9 MiB |
| **Nginx `1.31.8`** | 1.5 MB | OpenSSL 4, PCRE2, libc | 46.3–47.7 MiB (master + 10 workers) |

## 요약

이번 측정에서 `verify 3`의 처리량은 HTTP/1.1에서 **60,271 req/s**, HTTP/2에서 **51,299 req/s**로 `protect off`보다 각각 17%, 12% 낮았습니다. Gymbag은 `/.env` 요청을 **112,761 req/s**(p50 0.403 ms)로 차단했으며 업스트림에 도달한 요청은 없었습니다.

## WAF 마이크로벤치마크 (`go test -bench`)

로컬에서 WAF 엔진 벤치마크를 실행하려면 다음 명령을 씁니다.

```bash
go test -bench=BenchmarkEngineDecideHTTP -benchmem ./internal/waf
```

Apple M4(`darwin/arm64`, Go `1.27.5`) 측정 결과입니다.

| 벤치마크 | 시간 / 요청 | 바이트 / Op | 할당 횟수 / Op |
| :--- | ---: | ---: | ---: |
| `ProtectOff` (형태 검사 + ACME 우회) | **144.1 ns/op** | 288 B/op | 1 alloc/op |
| `Verify3_BlockDotEnv` (기본 차단 규칙 일치) | **191.2 ns/op** | 336 B/op | 2 allocs/op |
| `Verify0_ClearedCookie` (캐시된 HMAC 클리어런스) | **1,104 ns/op** | 368 B/op | 3 allocs/op |
| `Verify3_BrowserPassThrough` (전체 검사 + DFA) | **1,837 ns/op** | 368 B/op | 3 allocs/op |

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
