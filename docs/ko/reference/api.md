# REST API & Redis

## 공개 WAF 엔드포인트

보호되는 웹사이트에서 자동으로 제공됩니다.

| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/.waf/v1/session` | `site`, `protected`, `verify_level` (`0`–`3`), `verify_mode`, `clearance_ttl`, `cleared`, 그리고 인증된 경우 `expires_at` / `expires_in` 반환 |
| `DELETE` | `/.waf/v1/session` | 방문자의 클리어런스 쿠키 제거 (`204 No Content`) |
| `POST` | `/.waf/v1/challenges` | 일회용 SHA-256 PoW 챌린지 발급 (`201 Created`) |
| `POST` | `/.waf/v1/verifications` | PoW 풀이 검증, 서명된 클리어런스 쿠키 발급 및 `{"ok": true, "expires_in": <ttl>}` 반환 (`/.waf/verify` 별칭 지원) |
| `GET` | `/.waf/assets/{name}` | 내장 챌린지 PNG 에셋 제공 (`/.waf/v1/assets/{name}` 별칭, `ETag` 캐싱) |

## 인증 포털 엔드포인트 (SSH & Minecraft)

`verify_port`(기본 `8443`)에서 제공되며, `verify_port`가 `https_port`와 같고 HTTP 사이트가 활성화된 경우에는 `https_port`(`443`)에서 함께 제공됩니다.

| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/v/{token}` | SSH 또는 Minecraft 게이트 티켓용 브라우저 PoW 페이지 제공 (8자리 토큰 대소문자 미구분 매칭; `/verify/{token}` 별칭 지원) |
| `POST` | `/.waf/gate/verify` | `{token, challenge_id, nonce, verified}`를 검증하고 IP 인증 기록 저장 (`{"ok": true, "service": ..., "client_ip": ..., "expires_in": <ttl>}`) |
| `GET` | `/.waf/assets/{name}` | 내장 마스코트 PNG 제공 (`/.waf/v1/assets/{name}` 별칭 지원) |
| `GET` | `/.well-known/acme-challenge/{token}` | 포털 도메인 또는 RFC 8738 IP 인증서용 ACME HTTP-01 챌린지 응답 |

## 로컬 Admin REST API

`admin 127.0.0.1:2019`, `--admin 127.0.0.1:2019`, 또는 `GYMBAG_ADMIN=127.0.0.1:2019`로 활성화합니다.

모든 요청에는 `Authorization: Bearer <token>` 헤더가 필요합니다. 헤더가 없거나 토큰이 틀리면 `401 Unauthorized`를 받습니다. 토큰은 `admin_token`(Gymbagfile/JSON)이나 `GYMBAG_ADMIN_TOKEN`이 설정되어 있으면 그 값(16자 이상)이고, 그렇지 않으면 Gymbag이 처음 시작할 때 `<cert_dir>/admin_token`에 생성하는 무작위 토큰입니다(모드 `0600`, 패키지 서비스는 `/var/lib/gymbag/certs/admin_token`). `admin_token`이나 `GYMBAG_ADMIN_TOKEN`이 설정되어 있는 동안 Gymbag은 이 파일을 쓰지도 읽지도 않으며, 이전에 만들어진 파일은 비활성 상태로 남습니다. 이 파일은 삭제하세요. 남겨 두면 설정을 제거했을 때 다시 유효해집니다. Gymbag이 파일을 사용할 때 다른 사용자가 읽을 수 있으면 `0600`으로 제한하고, 제한할 수 없으면 시작을 거부합니다. `gymbag console`은 서버와 같은 설정, 환경, 작업 디렉터리로 실행하면 토큰을 자동으로 찾습니다(상대 경로 `cert_dir`는 작업 디렉터리를 기준으로 합니다). 그렇지 않으면 토큰을 직접 전달하세요. 설정한 토큰은 `GYMBAG_ADMIN_TOKEN=... gymbag console`, 생성된 토큰은 `--token-file`을 사용합니다. 토큰 파일을 root와 서비스만 읽을 수 있는 패키지 서비스에서는 `sudo gymbag console --token-file /var/lib/gymbag/certs/admin_token`입니다. `PUT /api/v1/config`는 실행 중인 서버만 바꾸고 설정 파일이나 환경은 바꾸지 않습니다. `admin_token`이나 `cert_dir`를 바꾸는 `PUT` 뒤에도 콘솔은 이전 토큰을 찾아 `401`을 받으므로 새 토큰을 직접 전달하세요.

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # 또는: cat ./certs/admin_token
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/health
```

::: warning Admin API는 루프백에만 두세요
Admin API는 정적 파일 루트, 업스트림, 규칙을 포함한 전체 설정을 교체하고 Minecraft 콘솔을 조작할 수 있습니다. `127.0.0.1:2019`에 두고 토큰 파일을 비공개로 유지하세요. API는 암호화되지 않은 HTTP로 제공되므로, 루프백이 아닌 `admin` 주소까지의 네트워크 경로에 있는 누구든 토큰을 읽을 수 있습니다. 또한 `Host`가 `localhost`나 `admin` 호스트 이름이 아닌 이름이거나(DNS 리바인딩 방지) `Origin`이 `Host`와 일치하지 않으면(브라우저 CSRF 방지) `403 Forbidden`으로 거부됩니다. 이 검사는 토큰을 대신하지 않습니다. IP 주소로 된 `Host`는 통과합니다.
:::

| 메서드 | 경로 | 설명 |
| :--- | :--- | :--- |
| `GET` | `/api/v1/health` | 상태, `sites_count`, `ssh_enabled`, `minecraft_enabled`, `tls_source`, `threat_entries`, `ai_entries`, `vpn_entries`, `remote_rules` 수, 그리고 `server_jar` 설정 시 `minecraft_server` 상태 (`running`, `pid`, `console_enabled`, `java_major`, `required_java`, `mc_version`, `restarts`, `eula_blocked`, `last_error`) |
| `GET` | `/api/v1/tls` | 활성 TLS 소스, 인증서 경로, SSL 공급자, HSTS 상태, 지원 CA 카탈로그 |
| `POST` | `/api/v1/tls/renew` | 즉시 인증서 갱신 및 원자적 리로드 강제 실행 |
| `GET` | `/api/v1/intel` | 위협·AI 크롤러·VPN/Tor 피드 수 (`vpn_detection_enabled`, `vpn_entries`, `vpn_cache_size`, `reputation_cache_size`), 갱신 타임스탬프, 피드별 상태 (`threat`, `ai`, `vpn`) |
| `POST` | `/api/v1/intel/refresh` | 모든 위협, VPN, AI 피드 즉시 새로고침 |
| `GET` | `/api/v1/rules/remote` | 원격 규칙 URL, 로드된 규칙 수, 캐시 상태, 마지막 오류 |
| `POST` | `/api/v1/rules/remote/refresh` | 원격 규칙 URL 가져오기 및 WAF 엔진 원자적 리로드 |
| `GET` | `/api/v1/config` | 활성 런타임 설정 출력 (`secret`, `admin_token`, `key_password`, `eab_hmac_key`, Redis 비밀번호 마스킹) |
| `PUT` | `/api/v1/config` | 활성 런타임 설정 검증 후 교체. `secret`, `admin_token`, `key_password`, `eab_hmac_key`는 마스킹된 값이나 빈 값을 보내거나 생략하면 현재 값을 유지하므로, `PUT`으로 `admin_token`을 제거해 토큰 파일로 전환할 수는 없습니다(설정에서 제거한 뒤 재시작하세요). 마스킹된 Redis 비밀번호는 복원되며, 이를 유지할 수 없는 Redis URL은 `422` |
| `GET` | `/api/v1/sites` | 설정된 웹사이트 및 WAF 정책 나열 |
| `POST` | `/api/v1/sites` | 런타임에 웹사이트 추가 (`201 Created`) |
| `GET` | `/api/v1/sites/{domain}` | 단일 웹사이트 설정 조회 |
| `PUT` | `/api/v1/sites/{domain}` | 웹사이트 설정 교체 |
| `PATCH` | `/api/v1/sites/{domain}` | `verify_level`, `protect`, `difficulty`, `clearance_ttl`, `upstreams`, `rate_limit`, `rules`, `remote_rules`, `routes`, `headers`, `auth`, `clear_auth`, `mascot`, `clear_mascot`, `rule_sources` 실시간 패치 |
| `DELETE` | `/api/v1/sites/{domain}` | 웹사이트 삭제 (`204 No Content`; SSH와 Minecraft가 모두 꺼진 상태에서 마지막 남은 사이트를 삭제하려 하면 `409 Conflict` 반환) |
| `GET` | `/api/v1/sites/{domain}/rules` | 웹사이트의 로컬 사용자 지정 규칙 나열 |
| `POST` | `/api/v1/sites/{domain}/rules` | 사용자 지정 규칙 추가 (`201 Created`) |
| `PUT` | `/api/v1/sites/{domain}/rules` | 웹사이트의 모든 사용자 지정 규칙 교체 |
| `DELETE` | `/api/v1/sites/{domain}/rules/{index_or_name}` | 숫자 인덱스 또는 `name`으로 사용자 지정 규칙 삭제 (`204 No Content`) |
| `GET` | `/api/v1/minecraft/console` | JSON 콘솔 스냅샷(`running`, `pid`, `console_enabled`, `lines`) 또는 실시간 SSE 스트림(`?stream=1` / `Accept: text/event-stream`) 반환, `?since=<seq>` (`Last-Event-ID`) 및 `?limit=<n>` 지원; 비활성 시 `403 console_disabled` 반환 |
| `POST` | `/api/v1/minecraft/console` | 관리형 Minecraft 서버 콘솔에서 `{"command":"..."}` 실행 (수동 `stop` 후 일시 중지된 경우 `"start"` 지원); 비활성 시 `403 console_disabled`, 중지 상태면 `409 not_running` 반환 |

### 실시간 완화 예시

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # 패키지 서비스. 그 외에는 <cert_dir>/admin_token 또는 설정한 admin_token

# app.example.com을 verify level 0과 30분 클리어런스 유지 시간으로 강화
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"verify_level": 0, "difficulty": 5, "clearance_ttl": 1800}'

# 경로 라우트, 응답 헤더, 로컬 규칙 소스를 실시간 패치
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"routes": [{"path": "/static/*", "strip_prefix": "/static", "root": "./dist", "browse": true}], "headers": {"X-Served-By": "gymbag"}, "rule_sources": [{"source": "./rules.d", "dynamic": true}]}'

# Gymbagfile을 고치지 않고 악성 CIDR 차단
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com/rules \
  -H "Content-Type: application/json" \
  -d '{"name": "drop-abusive-subnet", "action": "block", "ips": ["198.51.100.0/24"]}'

# 원격 규칙과 위협/VPN/AI 피드 새로고침
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/rules/remote/refresh
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/intel/refresh
```

## Redis 공유 상태

Gymbag은 `redis://` 및 `rediss://` URL을 지원하는 순수 Go RESP2 Redis 클라이언트를 내장하고 있습니다. `redis`(또는 `GYMBAG_REDIS_URL`)에 Redis 인스턴스를 지정하면 다음 상태를 공유할 수 있습니다.

- 일회용 HTTP 및 게이트 PoW 챌린지 (`gymbag:challenge:<id>`)
- 고정 윈도우 IP별 속도 제한 (`gymbag:rate:<key>`)
- SSH 및 Minecraft 브라우저 인증 티켓 (`gymbag:ticket:<token>`)과 IP 인증 기록 (`gymbag:clearance:<service>:<ip>`)

시작 시 Redis에 연결할 수 없으면 경고를 로그에 남기고 제한된 크기의 64-샤드 인메모리 스토어(만료된 항목과 가장 오래된 챌린지/게이트 티켓 항목을 자동 축출)로 폴백합니다. 바로 띄울 수 있는 Compose 스택은 [Docker, Podman, Daemonless & Apple container 가이드](/ko/guide/docker)를 참고하세요.
