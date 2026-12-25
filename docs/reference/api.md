# REST APIs & Redis

## Public WAF Endpoints

Served automatically on protected websites:

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/.waf/v1/session` | Returns `site`, `protected`, `verify_level` (`0`–`3`), `verify_mode`, `clearance_ttl`, `cleared`, and (when cleared) `expires_at` / `expires_in` |
| `DELETE` | `/.waf/v1/session` | Clears the visitor's clearance cookie (`204 No Content`) |
| `GET` | `/.waf/v1/challenges` | Describes the active verification method (`pow`, `turnstile`, `recaptcha_v2`, `recaptcha_v3`, `hcaptcha`, `arkose`, `friendly_captcha`) and public keys |
| `POST` | `/.waf/v1/challenges` | Issues a single-use SHA-256 PoW challenge when `verification.method` is `pow` (`201 Created`) |
| `POST` | `/.waf/v1/verifications` | Verifies PoW (`challenge_id`, `nonce`, `verified`) or third-party CAPTCHA (`captcha_token`), sets the clearance cookie, returns `{"ok": true, "expires_in": <ttl>}` (`/.waf/verify` alias) |
| `GET` | `/.waf/assets/{name}` | Serves embedded challenge PNG assets (`/.waf/v1/assets/{name}` alias, cached via `ETag`) |

## Verification Portal Endpoints (SSH & Minecraft)

Served on `verify_port` (default `8443`), or on `https_port` (`443`) when `verify_port` matches `https_port` and HTTP sites are enabled:

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/v/{token}` | Serves the browser PoW page for an SSH or Minecraft gate ticket (8-char tokens matched case-insensitively; `/verify/{token}` alias supported) |
| `POST` | `/.waf/gate/verify` | Verifies `{token, challenge_id, nonce, verified}` and stores an IP clearance (`{"ok": true, "service": ..., "client_ip": ..., "expires_in": <ttl>}`) |
| `GET` | `/.waf/assets/{name}` | Embedded mascot PNGs (`/.waf/v1/assets/{name}` alias supported) |
| `GET` | `/.well-known/acme-challenge/{token}` | ACME HTTP-01 challenge response for portal domain or RFC 8738 IP certs |

## Local Admin REST API

Enable with `admin 127.0.0.1:2019`, `--admin 127.0.0.1:2019`, or `GYMBAG_ADMIN=127.0.0.1:2019`.

Every request needs an `Authorization: Bearer <token>` header; requests without it, or with a wrong token, get `401 Unauthorized`. The token is `admin_token` (Gymbagfile/JSON) or `GYMBAG_ADMIN_TOKEN` when set (at least 16 characters), otherwise a random token Gymbag generates on first start in `<cert_dir>/admin_token` (mode `0600`; `/var/lib/gymbag/certs/admin_token` for the packaged service). While `admin_token` or `GYMBAG_ADMIN_TOKEN` is set, Gymbag neither writes nor reads that file, and a file left from earlier stays inactive; delete it, or it becomes valid again if you remove the setting. When Gymbag does use the file and other users can read it, Gymbag restricts it to `0600` or refuses to start. `gymbag console` finds the token on its own when it runs with the server's config, environment, and working directory (a relative `cert_dir` is resolved from it). Otherwise give it the token: `GYMBAG_ADMIN_TOKEN=... gymbag console` for a configured token, or `--token-file` for a generated one; for the packaged service, whose token file only root and the service can read, that is `sudo gymbag console --token-file /var/lib/gymbag/certs/admin_token`. `PUT /api/v1/config` changes only the running server, not its config file or environment: after a `PUT` that changes `admin_token` or `cert_dir`, the console still finds the old token and gets `401`, so pass it the new one.

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # or: cat ./certs/admin_token
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/health
```

::: warning Keep the Admin API on Loopback
The Admin API can replace the whole configuration, including static file roots, upstreams, and rules, and drive the Minecraft console. Keep it on `127.0.0.1:2019` and keep the token file private: it is served over plain HTTP, so anyone on the network path to a non-loopback `admin` address can read the token. Requests are also rejected with `403 Forbidden` when their `Host` is a name other than `localhost` or the `admin` host (against DNS rebinding) or their `Origin` doesn't match `Host` (against browser CSRF). These checks don't replace the token: an IP-address `Host` passes them.
:::

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/api/v1/health` | Status, `sites_count`, `ssh_enabled`, `minecraft_enabled`, `tls_source`, `threat_entries`, `ai_entries`, `vpn_entries`, `remote_rules` count, and `minecraft_server` status (`running`, `pid`, `console_enabled`, `java_major`, `required_java`, `mc_version`, `restarts`, `eula_blocked`, `last_error`) when `server_jar` is configured |
| `GET` | `/api/v1/tls` | Active TLS source, cert path, SSL provider, HSTS state, and supported CA catalog |
| `POST` | `/api/v1/tls/renew` | Force immediate certificate renewal and atomic reload |
| `GET` | `/api/v1/intel` | Threat, AI crawler, and VPN/Tor feed counts (`vpn_detection_enabled`, `vpn_entries`, `vpn_cache_size`, `reputation_cache_size`), refresh timestamps, and per-feed status (`threat`, `ai`, `vpn`) |
| `POST` | `/api/v1/intel/refresh` | Refresh all threat, VPN, and AI feeds immediately |
| `GET` | `/api/v1/rules/remote` | Remote rule URLs, loaded rule counts, cache status, and last errors |
| `POST` | `/api/v1/rules/remote/refresh` | Fetch remote rule URLs and reload the WAF engine atomically |
| `GET` | `/api/v1/config` | Dump active runtime config (`secret`, `admin_token`, `key_password`, `eab_hmac_key`, and the Redis password redacted) |
| `PUT` | `/api/v1/config` | Validate and replace the active runtime configuration. `secret`, `admin_token`, `key_password`, and `eab_hmac_key` keep their current values when sent redacted or empty, or left out, so a `PUT` can't remove `admin_token` to switch to the token file (remove it from the config and restart instead). A redacted Redis password is restored; a Redis URL that can't keep it gets `422` |
| `GET` | `/api/v1/sites` | List configured websites and WAF policies |
| `POST` | `/api/v1/sites` | Add a website at runtime (`201 Created`) |
| `GET` | `/api/v1/sites/{domain}` | Inspect one website's configuration |
| `PUT` | `/api/v1/sites/{domain}` | Replace a website's configuration |
| `PATCH` | `/api/v1/sites/{domain}` | Live-patch `verify_level`, `protect`, `difficulty`, `clearance_ttl`, `upstreams`, `rate_limit`, `rules`, `remote_rules`, `routes`, `headers`, `auth`, `clear_auth`, `mascot`, `clear_mascot`, or `rule_sources` |
| `DELETE` | `/api/v1/sites/{domain}` | Remove a website (`204 No Content`; returns `409 Conflict` on the last remaining site when neither SSH nor Minecraft is active) |
| `GET` | `/api/v1/sites/{domain}/rules` | List local custom rules on a website |
| `POST` | `/api/v1/sites/{domain}/rules` | Append a custom rule (`201 Created`) |
| `PUT` | `/api/v1/sites/{domain}/rules` | Replace all custom rules on a website |
| `DELETE` | `/api/v1/sites/{domain}/rules/{index_or_name}` | Delete a custom rule by numeric index or `name` (`204 No Content`) |
| `GET` | `/api/v1/minecraft/console` | Return JSON console snapshot (`running`, `pid`, `console_enabled`, `lines`) or live SSE stream (`?stream=1` / `Accept: text/event-stream`), supporting `?since=<seq>` (`Last-Event-ID`) and `?limit=<n>`; returns `403 console_disabled` when off |
| `POST` | `/api/v1/minecraft/console` | Execute `{"command":"..."}` on the managed Minecraft server console (supports `"start"` when paused after a manual `stop`); returns `403 console_disabled` when off or `409 not_running` when stopped |

### Live Mitigation Examples

```bash
TOKEN=$(sudo cat /var/lib/gymbag/certs/admin_token)   # packaged service; otherwise <cert_dir>/admin_token, or your admin_token

# Tighten app.example.com to verify level 0 with a 30-minute clearance window
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"verify_level": 0, "difficulty": 5, "clearance_ttl": 1800}'

# Patch path routes, response headers, and local rule sources live
curl -X PATCH -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com \
  -H "Content-Type: application/json" \
  -d '{"routes": [{"path": "/static/*", "strip_prefix": "/static", "root": "./dist", "browse": true}], "headers": {"X-Served-By": "gymbag"}, "rule_sources": [{"source": "./rules.d", "dynamic": true}]}'

# Block an abusive CIDR without editing Gymbagfile
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/sites/app.example.com/rules \
  -H "Content-Type: application/json" \
  -d '{"name": "drop-abusive-subnet", "action": "block", "ips": ["198.51.100.0/24"]}'

# Refresh remote rules and threat/VPN/AI feeds
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/rules/remote/refresh
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/intel/refresh

# Attach / send a command to the managed Minecraft server console (requires minecraft.console: true)
curl -N -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:2019/api/v1/minecraft/console?stream=1"
curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:2019/api/v1/minecraft/console \
  -H "Content-Type: application/json" \
  -d '{"command": "say Maintenance in 5 minutes"}'
```

## Redis Shared State

Gymbag includes a pure-Go RESP2 Redis client supporting `redis://` and `rediss://` URLs. Point `redis` (or `GYMBAG_REDIS_URL`) at your Redis instance to share:

- Single-use HTTP and gate PoW challenges (`gymbag:challenge:<id>`)
- Fixed-window per-IP rate limits (`gymbag:rate:<key>`)
- SSH and Minecraft browser verification tickets (`gymbag:ticket:<token>`) and IP clearances (`gymbag:clearance:<service>:<ip>`)

If Redis is unreachable at startup, Gymbag logs a warning and falls back to its bounded, 64-shard in-memory store (evicting expired and oldest challenge/gate-ticket entries automatically). See the [Docker & Docker Compose guide](/guide/docker) for a ready-to-run Compose stack.
