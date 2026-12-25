# Gymbag — agent guide

Single-binary Go reverse proxy with proof-of-work WAF, SSH/Minecraft TCP gating, TLS/ACME, and a local Admin REST API. **Stdlib only** (no third-party Go modules).

## Layout

| Path | Role |
|------|------|
| `cmd/gymbag/` | CLI entry (`internal/cli`) |
| `internal/cli/` | Flags, `init`, `config`, `service`, `console` |
| `internal/config/` | `gymbag.json` / Gymbagfile load, nginx/apache/caddy import |
| `internal/server/` | HTTP(S) gateway, middleware, **Admin API** (`admin.go`), runtime lifecycle |
| `internal/proxy/` | Reverse proxy, WebSocket, headers |
| `internal/waf/` | PoW challenges, rules, remote rulesets, pages (`go:embed`) |
| `internal/store/` | In-memory / Redis: challenges, gate tickets, clearance, rate limits |
| `internal/tcpguard/` | SSH & Minecraft verification portals |
| `internal/tlsmanager/` | ACME, local PKI, cert renew |
| `internal/intel/` | IP reputation, VPN, AI-bot lists |
| `docs/` | Human docs (VitePress); **REST reference:** `docs/reference/api.md` (and `docs/zh/reference/api.md`) |

## Commands

```bash
go build -o gymbag ./cmd/gymbag
go test ./...
go test -coverprofile=coverage.out ./...
gofmt -w .
./gymbag validate
./gymbag init -d app.example.com -u http://127.0.0.1:3000
```

Go **1.27+** (`go.mod` pins toolchain). CI: `.github/workflows/ci.yml` runs `go test -race ./...` on Linux.

### Windows notes

Some tests skip platform-specific behavior (FIFO static files, systemd unit paths, `*` in filenames, Java discovery fixtures). Run full fidelity on Linux before release.

## Admin REST API (for humans and tools)

- Base: `http://127.0.0.1:2019/api/v1` when `admin` is enabled (default bind is loopback).
- **Auth:** `Authorization: Bearer <token>` from `admin_token` in config, `GYMBAG_ADMIN_TOKEN`, or `<cert_dir>/admin_token` (file mode `0600`).
- Resource style: nouns under `/api/v1/` — `health`, `config`, `tls`, `sites`, `intel`, `rules/remote`, `minecraft/console`.
- Methods: `GET` read, `PUT`/`PATCH` mutate sites, `POST` actions (`tls/renew`, `intel/refresh`, `rules/remote/refresh`).
- Errors: JSON body with `error` / status; prefer **404** for unknown site, **405** for wrong method, **401** without bearer token.

Do not expose the Admin API on untrusted interfaces without TLS and network policy.

## Security boundaries

- **WAF / PoW:** Challenges and SSH/Minecraft gate tickets must be **single-use**. Store layer uses `ConsumeChallenge` / `ConsumeGateTicket` (atomic delete) to prevent replay races.
- **TLS:** Termination and client cert paths validated in `internal/server` and `internal/tlsmanager`.
- **Static files:** Path traversal and FIFO/symlink hardening in `internal/server` (Unix tests in `hardening_test.go`).
- **Secrets:** Never commit `certs/`, `.env`, or `admin_token`. Clearance HMAC secret under cert dir.

## SOLID / design notes

- **DIP:** `ConfigController`, `ChallengeStore`, `GateStore` interfaces in `server` / `store` / `waf` allow tests and Redis/memory backends.
- **SRP:** `proxy` (upstream), `waf` (policy), `server` (orchestration), `cli` (UX).
- Prefer small interfaces on the consumer side; avoid drive-by refactors in unrelated packages.

## Setup skill (operators, not code changes)

Guided deploy/config: `.claude/skills/gymbag-setup/SKILL.md` — use `/gymbag-setup` in Claude Code, not in shell.

## Coverage expectations

The project has broad integration tests in `internal/server` but **does not** target 99% line coverage globally. When adding code, test security-sensitive paths (auth, consume-once, path canonicalization) and run `go test -cover` on touched packages.