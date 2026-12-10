# Gymbag Security Audit

| | |
| :--- | :--- |
| **Date** | 2026-12-10 |
| **Audited revision** | `bd90a6a` (upstream `main` after sync), fixes on branch `fix/security-audit-2026-12` |
| **Scope** | All Go code (`cmd/`, `internal/`, about 56k lines), `install.sh`, container files, Nix module, packaging, GitHub Actions workflows |
| **Method** | Manual review of every package, a failing reproduction test written for each code finding before fixing it, plus `go vet`, `go test -race`, `govulncheck`, `gosec`, `actionlint`, and `shellcheck` |

## About "100% secure"

No audit can prove a program has no vulnerabilities left, and this report does not claim that. What it does say:

- Every issue found in this review is fixed, or listed under [Design limitations](#design-limitations-and-recommendations) with the reason it can't be fixed in code.
- Each Go code fix has a regression test that failed before the fix and passes after it. The workflow (GB-11) and installer (GB-24) changes are checked with `actionlint`, `shellcheck`, and the install tests, including one that runs the installer with GNU Wget against an HTTPS server that redirects to plain HTTP.
- The full suite passes with the race detector, and `govulncheck` reports no known vulnerabilities with Go 1.27.4 or 1.27.5. `go.mod` requires 1.27.4 and selects the 1.27.5 toolchain, whose security fixes aren't in the vulnerability database yet (GB-25). Gymbag has no third-party Go modules.
- Three rounds of automated review of the fix PR (CodeRabbit, Codex) found gaps in nine of the first-round fixes (GB-02, GB-03, GB-06, GB-08, GB-09, GB-12, GB-21, GB-24, GB-25), and the follow-up turned up GB-26. Those are closed as well; each section below describes the final fix and lists its tests.

Before a production launch it is still worth adding continuous fuzzing of the Minecraft/SSH/HTTP parsers and an independent penetration test of a staging deployment. Then keep watching Go security releases. The new `CI` workflow runs `govulncheck` on every pull request.

## Summary

| ID | Finding | Severity | Status |
| :--- | :--- | :--- | :--- |
| [GB-01](#gb-01-minecraft-verification-bypass-through-a-legacy-ping-prefix) | Minecraft verification bypass through a legacy-ping (`0xFE`) prefix | **High** | Fixed |
| [GB-02](#gb-02-unauthenticated-admin-api) | Unauthenticated Admin API (local privilege escalation; remote takeover if bound beyond loopback) | **High** | Fixed |
| [GB-03](#gb-03-path-parameters-bypass-route-and-forward-auth-matching) | `;` path parameters bypass route and forward-auth matching on servlet backends | **High** (conditional) | Fixed |
| [GB-04](#gb-04-underscore-header-names-spoof-identity-and-client-ip) | Underscore header names (`Remote_User`, `X_Forwarded_For`) spoof identity and client IP on CGI/WSGI/Rack/PHP backends | **High** (conditional) | Fixed |
| [GB-05](#gb-05-ssh-backend-exposed-after-a-reboot) | SSH backend exposed after a reboot (non-persistent firewall rules), and firewalld rule was IPv4-only | **High** (conditional) | Fixed |
| [GB-06](#gb-06-options-requests-skip-the-proof-of-work-gate) | OPTIONS requests skip the proof-of-work gate | Medium | Fixed |
| [GB-07](#gb-07-connection-header-strips-forward-auth-identity-headers) | `Connection` header strips forward-auth identity headers | Medium | Fixed |
| [GB-08](#gb-08-client-supplied-forwarding-and-override-headers-reach-backends) | Client-supplied `Forwarded`, `X-Original-URL`, `X-Forwarded-Ssl/Port/Prefix`, and client-IP headers reach backends | Medium | Fixed |
| [GB-09](#gb-09-static-routes-serve-dotfiles-and-follow-symlinks-out-of-the-root) | Static routes serve dotfiles (`.git`, `.env`) and follow symlinks out of the root | Medium | Fixed |
| [GB-10](#gb-10-forward-auth-fails-open-on-an-invalid-endpoint) | Forward auth fails open on an invalid endpoint URI | Medium | Fixed |
| [GB-11](#gb-11-cirelease-pipeline-supply-chain-exposure) | CI/release pipeline: unpinned actions (one on `@main`) with write tokens, tag names interpolated into shell | Medium | Fixed |
| [GB-12](#gb-12-admin-config-endpoint-leaks-secrets) | `GET /api/v1/config` leaks the Redis password (and would leak the new admin token) | Low | Fixed |
| [GB-13](#gb-13-no-minimum-length-for-the-clearance-secret) | No minimum length for the clearance HMAC secret | Low | Fixed |
| [GB-14](#gb-14-invalid-defaults-silently-replaced) | Invalid global `defaults` silently replaced, dropping block rules (also for SSH/Minecraft) | Low | Fixed |
| [GB-15](#gb-15-absolute-form-request-spoofs-https) | Absolute-form request line makes a plain-HTTP request look like HTTPS (`X-Forwarded-Proto`, HSTS) | Low | Fixed |
| [GB-16](#gb-16-websocket-tunnel-opened-without-a-valid-handshake) | WebSocket tunnel opened without a valid `Sec-WebSocket-Accept` | Low | Fixed |
| [GB-17](#gb-17-a-panic-in-an-ssh-or-minecraft-handler-crashes-the-process) | A panic in an SSH/Minecraft handler would crash the whole process | Low | Fixed |
| [GB-18](#gb-18-threat-feeds-accepted-any-prefix) | Threat/VPN/AI feeds accepted any prefix, including `0.0.0.0/0` and bogons | Low | Fixed |
| [GB-19](#gb-19-cleared-clients-skipped-rate-limiting-on-verify-rule-paths) | Cleared clients skipped rate limiting and threat intel on `verify`-rule paths | Low | Fixed |
| [GB-20](#gb-20-redis-rate-limit-key-could-lose-its-expiry) | Redis rate-limit key could lose its expiry and rate-limit a client forever | Low | Fixed |
| [GB-21](#gb-21-custom-mascot-assets-served-as-active-documents) | Custom mascot assets (e.g. SVG) served as active documents on every site's origin | Low | Fixed |
| [GB-22](#gb-22-secrets-in-world-readable-generated-configs) | `gymbag init` writes secrets into a world-readable config without warning | Low | Mitigated (warning) |
| [GB-23](#gb-23-gymbagfile-formatter-dropped-secret) | Gymbagfile formatter dropped `secret` on rewrite | Low | Fixed |
| [GB-24](#gb-24-installer-allowed-https-downgrade) | Installer followed redirects from HTTPS to plain HTTP (`curl`, and the `wget`/`fetch` fallbacks) | Low | Fixed |
| [GB-25](#gb-25-release-binaries-built-with-a-vulnerable-go-toolchain) | Release binaries built with Go 1.27.0, which has 13 known standard-library vulnerabilities (HTTP/1 and HTTP/2 server crashes, HTTP/2 memory exhaustion); Go 1.27.5 fixes more | **High** | Fixed (needs a new release) |
| [GB-26](#gb-26-servlet-traversal-segments-ride-the-acme-allow-rule) | `/.well-known/acme-challenge/..;/..;/admin` skips proof of work, rate limiting, and custom rules on servlet backends | Medium (conditional) | Fixed |

---

## Findings

### GB-01: Minecraft verification bypass through a legacy-ping prefix

**Severity:** High. Any unverified client can join the protected server.
**Location:** `internal/tcpguard/minecraft.go:451` (legacy ping branch of `HandleConn`)

When the first byte of a connection was `0xFE` (the legacy pre-1.7 Server List Ping), Gymbag ran only the block check and then relayed the **entire raw connection** to the backend. Vanilla and Paper's `LegacyQueryHandler` hands any `0xFE` data that is not a well-formed legacy ping to the normal frame decoder. That decoder reads `FE 00` or `FE 01` as a VarInt frame length (126 or 254).

**Impact:** A client can send `FE 00` followed by a 126-byte Login handshake and a Login Start packet. Gymbag relays it as a "ping", and the backend accepts it as a normal login. That skips proof of work, the verify level, and the verification limbo entirely, even at `verify 0`.

**Fix:** `readLegacyPing` (`minecraft.go:696`) accepts only the three byte-exact forms real clients send: `FE`, `FE 01`, and `FE 01 FA` + `MC|PingHost`. Each is validated field by field, and data buffered after a 1.6 ping is rejected. `relayLegacyPing` (`minecraft.go:750`) writes exactly the validated ping and relays only the backend's answer back, bounded in size and time, and closes both sockets when Gymbag shuts down. No further client bytes are ever forwarded.

**Tests:** `TestLegacyPingPrefixCannotSmuggleLogin` (reproduced the bypass for both prefixes), `TestGenuineLegacyPingsStillReachBackend`, `TestLegacyPingWithTrailingDataIsNotForwarded`, `TestLegacyPingRelayStopsWhenContextEnds`.

### GB-02: Unauthenticated Admin API

**Severity:** High (local privilege escalation). Critical when `admin` is bound beyond loopback.
**Location:** `internal/server/admin.go`, `internal/server/runtime.go` (admin listener)

The Admin API had no authentication. The only protection was a `Host`/`Origin` check against DNS rebinding and CSRF. Anything able to reach the port, including every local user on the machine, could do all of the following:

- replace the configuration, for example adding a static route with `root /` to read any file the Gymbag process can read: `/etc/shadow`, private keys, and the clearance secret when Gymbag runs as root (as the SSH guide suggests);
- repoint upstreams, disable protection, and change rules;
- run arbitrary Minecraft console commands (`op`, `stop`, ...).

**Fix:** Every Admin API request now needs `Authorization: Bearer <token>`, compared in constant time (`AdminTokenAuth`, `admin.go:182`). The token comes from `admin_token` (Gymbagfile/JSON) or `GYMBAG_ADMIN_TOKEN`, minimum 16 characters. Otherwise a random 256-bit token is generated on first start in `<cert_dir>/admin_token` with mode `0600` (`ResolveAdminToken`, `runtime.go:209`), using the same mechanism as the clearance secret. `gymbag console` reads the token automatically, with `--token-file` available as an override. Gymbag logs a warning when `admin` listens beyond loopback, because the API is plain HTTP. The admin listener also gained an `IdleTimeout`.

Review of the first version found three gaps, now closed:

- An existing token or secret file that other users could read was only tightened to `0600` when possible. If that failed (for example a root-owned `0644` file on a mounted volume), Gymbag logged a warning and used the token anyway. It now refuses to start (`restrictSecretFile`). An existing empty file is restricted the same way. A new value is written to a private temporary file and renamed into place, so a failed write never leaves a truncated token behind, and a file holding fewer than 16 characters is refused. A file that exists but can't be read is reported instead of being replaced.
- A config reload that removed `admin_token` kept the removed token valid. Reloads now resolve the token again before applying anything, switch to `<cert_dir>/admin_token`, and fail if the token can't be loaded. The new token is stored under the same lock as the config, so concurrent reloads can't pair one reload's token with another's config.
- A configured token with surrounding whitespace could never match, because the `Authorization` header loses it. Validation trims it and rejects control characters.

**Tests:** `TestAdminTokenAuth`, `TestSecretFileOthersCanReadIsRejectedWhenItCannotBeRestricted`, `TestEmptyTokenFileOthersCanReadIsNotFilled`, `TestShortSecretFileIsRefused`, `TestUnreadableTokenFileIsNotReplaced`, `TestReloadWithoutAdminTokenSwitchesToTheTokenFile`, `TestAdminTokenWhitespaceAndControlCharacters`. `TestRuntimeSSHOnlyAndAdminHealth` and `TestRuntimeMinecraftAutoStartWithServerJar` check the live listener: no token, a wrong token, and the `Basic` scheme get 401, the generated file is `0600`, and the right token works. `TestCLIMinecraftConsoleConfigAndCommand` covers the CLI sending the token and showing a hint on 401.

### GB-03: Path parameters bypass route and forward-auth matching

**Severity:** High when the backend is a servlet container (Tomcat, Jetty, Spring, Undertow) and access control is path-based.
**Location:** `internal/config/routes.go:259` (`CanonicalMatchPath`)

Servlet containers strip `;parameters` from every path segment before routing, so `/admin;x/users` and `/public/..;/admin/users` are `/admin/users` to them. Gymbag's canonicalization did not do this. A request for `/public/..;/admin/users` matched an `except_paths /public/*` auth exception. It was forwarded **without authentication**, and the backend served `/admin/users`. `/admin;x/users` also skipped any route or WAF rule written as `/admin/*`.

**Fix:** Matching considers both readings of a path with parameters. `CanonicalMatchPath` drops `;parameters` per segment before resolving `.`/`..` (the servlet reading), and `CanonicalPath` keeps them (every other backend's reading).

- An auth exception (`AppliesToRequestPath`) or WAF `allow` rule only applies when it covers both readings. Auth, `block` and `verify` rules, and exploit-probe paths apply when they cover either.
- A request whose two readings select differently configured routes gets 400, since Gymbag can't know which one the backend acts on.
- `..;` segments are rejected as traversal (GB-26).
- `strip_prefix` removes the prefix from the reading that matched the route: it compares the prefix segment by segment without their parameters, so `/api;x/v1/cart` on the prefix `/api/v1` is forwarded as `/cart`, not unstripped.

Forwarding otherwise uses the original path, so `;jsessionid=` still reaches the backend.

The first version of this fix used only the servlet reading. Review found that it let `/public;x/secret` use a `/public/*` auth exception, although a backend that keeps parameters serves that path from outside `/public/`. The dual check closes that. Review also found that a strip-prefix route could forward a different path than the one it matched. Rejecting `..;` and refusing disagreeing routes covered most cases, but not a route such as `/api*` whose pattern matches both readings; the segment-wise `strip_prefix` covers it.

**Tests:** `TestPathParametersCannotDodgeRouteAuth` (reproduced the auth bypass, and the exception bypass of the first version), `TestPathParametersThatChangeTheRouteAreRefused`, `TestStripPrefixRemovesParameterBearingPrefixSegments`, `TestApplyStripPrefixIgnoresPathParametersInThePrefix`, `TestCustomRulesHoldWithAndWithoutPathParameters`, `TestSuspiciousPathsMatchWithAndWithoutPathParameters`, `TestCanonicalMatchPathDropsPathParameters`, `TestStripPrefixKeepsPathParametersForBackend`.

### GB-04: Underscore header names spoof identity and client IP

**Severity:** High for backends that read headers through CGI-style environment variables, such as PHP, Rack, WSGI, and Perl/CGI servers that map `_` and `-` to the same variable.
**Location:** `internal/server/auth.go`, `internal/proxy/headers.go`

CGI, WSGI, Rack, and PHP turn both `Remote-User` and `Remote_User` into `HTTP_REMOTE_USER`. Gymbag stripped a client's `Remote-User` before injecting the one forward auth vouched for, but forwarded `Remote_User: admin` untouched. The same applied to `X_Forwarded_For` and `X_Real_IP`. nginx drops such headers by default (`underscores_in_headers off`) for exactly this reason, and Puma fixed the same collision on its side in 2024 (CVE-2024-45614).

**Fix:** `DeleteUnderscoreVariants` (`headers.go:127`) removes any header whose name matches a protected header once `_` is read as `-`. That covers forward-auth identity headers (`auth.go:258`), every `X-Forwarded-*`/`X-Real-IP`/client-IP header Gymbag sets or strips, and the spoofable headers of GB-08. Unrelated underscore headers (`X_Api_Key`) are still forwarded.

**Test:** `TestUnderscoreHeaderVariantsCannotSpoofIdentityOrClientIP`.

### GB-05: SSH backend exposed after a reboot

**Severity:** High when the host uses nftables, iptables, or ipfw (no ufw/firewalld). It is a complete bypass of the SSH gate.
**Location:** `internal/setup/ssh.go`

`gymbag init -t ssh` moved sshd to a random port but left it listening on all interfaces. Only firewall rules kept the backend private. The rules written through `nft`, `iptables`, and `ipfw` are not persisted, so after a reboot sshd was reachable directly on its random high port, bypassing verification. The firewalld rich rule was also IPv4-only.

**Fix:**
- The managed sshd block now also sets `ListenAddress 127.0.0.1` (`ssh.go:107`) and comments out other top-level `ListenAddress` lines, so the backend stays unreachable regardless of firewall state. This mirrors what the Minecraft setup already did with `server-ip`.
- Gymbag doesn't edit files that `sshd_config` includes (such as `/etc/ssh/sshd_config.d/*.conf`), and a `ListenAddress` there still makes sshd listen beyond loopback. After `sshd -t`, Gymbag runs `sshd -T` and warns about such listeners (`nonLoopbackSSHDListeners`). Operators must remove them, reload sshd, and check the running daemon's listeners (`ss -tlnp | grep sshd`), as the SSH/Minecraft guide now says.
- firewalld now gets an IPv6 rule as well.

**Tests:** `TestRewriteSSHDConfigBindsBackendToLoopback`, `TestNonLoopbackSSHDListeners`, `TestFirewalldBlocksBackendOverIPv4AndIPv6`.

### GB-06: OPTIONS requests skip the proof-of-work gate

**Severity:** Medium (a PoW bypass for scraping).
**Location:** `internal/waf/policy.go`, `internal/waf/rules.go`

The WAF allowed every OPTIONS request without clearance, through `MethodAllowRule(OPTIONS)`, the threat-intel "verify" path, and `verify` custom rules. Backends that serve content regardless of method (PHP, CGI, many catch-all handlers) returned full pages, so `curl -X OPTIONS` skipped proof of work.

**Fix:** Only genuine CORS preflights (OPTIONS with `Origin` and `Access-Control-Request-Method`) pass without clearance (`CORSPreflightAllowRule`, `policy.go:165`). They are forwarded for their CORS headers, but the response body is discarded (`responseWriterFor`, `middleware.go:192`). Any other OPTIONS request is challenged like a GET.

Review found that a preflight that also carried WebSocket upgrade headers still went to the WebSocket tunnel. The tunnel always sends GET upstream and relays a non-101 answer in full, so an uncleared client could read GET content through OPTIONS. `IsWebSocketUpgrade` now requires GET, as RFC 6455 does, so such a request is an ordinary bodyless preflight.

**Tests:** `TestOptionsRequestsDoNotBypassProofOfWork`, `TestOptionsBypassClosedForVerifyRulesAndThreatIntel`, `TestPreflightWithUpgradeHeadersCannotReadGETContent`.

### GB-07: Connection header strips forward-auth identity headers

**Severity:** Medium. Impact depends on the app, e.g. deny-by-group logic or apps that treat a missing group header as a default role. This is the same class as Traefik CVE-2024-45410.
**Location:** `internal/server/auth.go:306`

Headers named in `Connection` are hop-by-hop and are stripped before forwarding. A client sending `Connection: Remote-Groups` made Gymbag remove the `Remote-Groups` header forward auth had just injected, so the backend saw a request without the groups Authelia vouched for.

**Fix:** `protectInjectedHeaders` removes injected identity header names from the client's `Connection` header after injection.

**Test:** `TestConnectionHeaderCannotStripAuthIdentityHeaders`.

### GB-08: Client-supplied forwarding and override headers reach backends

**Severity:** Medium.
**Location:** `internal/proxy/headers.go:64`, `internal/server/gateway.go:154`

Gymbag overwrote `X-Forwarded-For/Host/Proto` and `X-Real-IP`, but passed through client-supplied headers that backends trust to rewrite the request:

| Header | Trusted by | Risk |
| :--- | :--- | :--- |
| `X-Original-URL`, `X-Rewrite-URL` | Symfony, Laminas/Zend, IIS | Path override bypasses Gymbag's path-based auth and WAF rules |
| `Forwarded`, `X-Forwarded-Ssl/Scheme/Port/Prefix/Server`, `Front-End-Https`, `X-Url-Scheme` | Spring, ASP.NET Core, Rack | Spoofed scheme, host, or port enables password-reset link poisoning and cache poisoning |
| `X-Forwarded-Uri/Method`, `X-Original-Method` | forward-auth chains, nginx `auth_request` | Spoofed authorization context |
| `True-Client-IP`, `X-Client-IP`, `CF-Connecting-IP`, `X-Cluster-Client-IP`, `Fastly-Client-IP` | Many apps | Client IP spoofing |

**Fix:** `SanitizeRequestHeaders` (`headers.go:108`) runs before forward auth and forwarding. It always drops the spoofable headers. It drops client-IP headers unless the TCP peer is a configured trusted proxy, so CDN setups keep working. `ForwardRequestHeaders` and `WebSocketForwardHeaders` also skip the spoofable headers as defense in depth.

Review found that the forwarder also dropped values forward auth injects under such a name (`copy_headers Allowed-Uri>X-Original-Url`). Forward auth now marks the headers it sets, and only those keep their values; client-supplied copies are still removed. A `copy_headers` mapping onto a header the forwarder removes or sets itself (hop-by-hop headers, `Host`, `X-Forwarded-For`, ...) fails validation instead of being dropped silently.

**Tests:** `TestSpoofableForwardingHeadersAreNotForwarded`, `TestClientIPHeadersFromTrustedProxiesAreKept`, `TestCopyHeadersIntoSpoofableHeaderNamesReachBackend`, `TestCopyHeadersRejectsReservedDestinations`.

### GB-09: Static routes serve dotfiles and follow symlinks out of the root

**Severity:** Medium (information disclosure).
**Location:** `internal/server/gateway.go:350` (`serveStaticRoute`)

Static routes served any file under `root`, including `.git/config`, `.env`, and `.htpasswd`, and listed them in directory listings. The path check was lexical only, so a symlink inside the root (for example in an upload directory) could point anywhere on the filesystem. Gymbag's default WAF rules only block root-level `/.env` and `/.git` on protected sites.

**Fix:** Files are opened through `os.Root` (Go 1.24+), so neither `..` nor a symlink can leave the root. Dotfiles and dot-directories return 404 and are hidden from listings (`hiddenFilterFS`). `/.well-known` stays reachable.

Review found that the first version only checked the request URL. The rule now also covers configured `index` and `fallback` files, symlinks inside the root that lead to a dotfile (`config -> .env`), listing entries for such links, and `\` as a separator (`/assets\.env` on Windows). `openVisible` resolves symlinks itself (`Root.Lstat`, `Root.Readlink`) and opens each directory as its own `os.Root`. It then checks that every directory and the final file it opens are the ones it inspected (`os.SameFile`). Someone who can write to the static root therefore can't swap a symlink between the check and the open; a second review found that gap in an intermediate version. FIFOs, sockets, and devices are never opened (opening a FIFO blocks), and a symlinked file is served with the MIME type of the requested name.

**Tests:** `TestStaticRouteHidesDotfilesAndStaysInsideRoot`, `TestStaticRouteDotfileRuleCoversSymlinksIndexAndFallback`, `TestStaticRouteDotfileCheckSurvivesSymlinkSwaps`, `TestStaticRouteSkipsSpecialFilesAndKeepsRequestedMIMEType` (the existing `TestRuntimeRoutesExecution` still passes).

### GB-10: Forward auth fails open on an invalid endpoint

**Severity:** Medium (a misconfiguration silently disables authentication).
**Location:** `internal/config/auth.go:186`, `internal/proxy/router.go:81`

`ForwardAuthConfig.Validate` never built the endpoint URL, so an `auth { uri ... }` that cannot be parsed (e.g. a stray `%`) passed validation. `compileAuth` then returned `nil`, and the site or route ran **without any authentication**.

**Fix:** Validation now builds the endpoint and rejects the config. `compileAuth` fails closed: if an invalid endpoint ever slips through, requests get 502 instead of losing auth.

**Tests:** `TestForwardAuthWithUnbuildableEndpointFailsValidation`, `TestCompileAuthFailsClosedOnBadEndpoint`.

### GB-11: CI/release pipeline supply-chain exposure

**Severity:** Medium (supply chain).
**Location:** `.github/workflows/*.yml`

- `release.yml` granted `contents: write` to every job. That included the Nix job, which ran `DeterminateSystems/nix-installer-action@main`, an unpinned branch. A compromise of that repository (as happened with `tj-actions/changed-files` in 2025) could have replaced release assets.
- Tag names (`inputs.tag`, `github.event.release.tag_name`) were interpolated directly into `run:` scripts. Git tags may contain `$(...)`, so a crafted tag meant shell injection in the release job.

**Fix:**
- Workflow-level permissions are `contents: read`; only the `release` job gets `contents: write`, only the image jobs get `packages: write`, and only the Pages deploy job gets `pages`/`id-token`.
- Tags reach scripts through environment variables and are validated against a version pattern.
- Every action is pinned to a commit SHA (`nix-installer-action` to v23).
- A new `ci.yml` runs `go vet`, `go test -race`, and `govulncheck` on pull requests and `main`. There was no PR CI before. Its first run found GB-25.

All workflows pass `actionlint`.

### GB-12: Admin config endpoint leaks secrets

**Severity:** Low after GB-02. It was Medium while the API was unauthenticated.
**Location:** `internal/config/types.go:1046`

`Config.Redacted()` masked `secret`, `key_password`, and `eab_hmac_key`, but not the password in `redis_url`. It also wouldn't have masked the new `admin_token`.

**Fix:** Both are redacted. Sending a redacted value back in `PUT /api/v1/config` keeps the current value instead of storing the placeholder. Review found three related gaps, now closed:

- The redacted Redis URL is built directly, so a username that happens to match the internal placeholder can't be masked instead of the password.
- A `redis_url` that `net/url` can't parse (`redis://:p%zz@host`) was returned unmasked, and the store logged its parse error, which quotes the whole URL. Such URLs are now masked textually, and the error no longer contains the URL.
- A `PUT` that changed the host of a redacted URL got the whole old URL back. Only the password is restored now, also when the client percent-encoded the marker, and an edit that can't keep the password gets `422` instead of being dropped.

**Tests:** `TestRedactedMasksAdminTokenAndRedisPassword`, `TestRedactURLPasswordOnlyMasksThePassword`, `TestRedactURLPasswordMasksUnparseableURLs`, `TestRestoreRedactedURLPassword`, `TestConfigPutKeepsEditsToARedactedRedisURL`, `TestConfigPutHandlesReencodedAndUnrestorableRedisURLs`, `TestUnparseableRedisURLErrorHidesThePassword`.

### GB-13: No minimum length for the clearance secret

**Severity:** Low (needs a weak operator choice).

A clearance cookie is a known message plus its HMAC. With a short, guessable `secret` such as `changeme`, an attacker who solves one challenge can brute-force the key offline and forge clearances for any IP and host.

**Fix:** `secret` and `admin_token` must be at least 16 characters (`types.go:1202`). The generated defaults are 256-bit random values. **Upgrade note:** configs with a shorter `secret` now fail validation with a clear error.

**Test:** `TestShortSecretsAreRejected`.

### GB-14: Invalid defaults silently replaced

**Severity:** Low.
**Location:** `internal/config/types.go:1199`

If the global `defaults` block failed validation (for example one bad IP in a block rule), it was silently replaced by the built-in defaults. That dropped every global rule, including the block rules that also guard SSH and Minecraft.

**Fix:** Invalid defaults are now a validation error. Unset fields are still filled in.

**Test:** `TestInvalidDefaultsAreAnErrorNotSilentlyReplaced`.

### GB-15: Absolute-form request spoofs HTTPS

**Severity:** Low.
**Location:** `internal/server/middleware.go:84`

`RequestScheme` trusted `r.URL.Scheme`, which an absolute-form request line (`GET https://host/ HTTP/1.1`) sets on a plain-HTTP connection. On direct-HTTP listeners, Gymbag then sent `X-Forwarded-Proto: https` and an HSTS header for an unencrypted request.

**Fix:** The scheme is decided by `r.TLS` only.

**Test:** `TestAbsoluteFormRequestCannotSpoofScheme`.

### GB-16: WebSocket tunnel opened without a valid handshake

**Severity:** Low (needs a backend that answers 101 to a non-WebSocket request).
**Location:** `internal/proxy/websocket.go:156`

After any 101 response, Gymbag spliced raw TCP between client and backend, outside every route, auth, and WAF check. A backend or SSRF target that answers 101 incorrectly would give the client a raw HTTP channel to the backend ("WebSocket smuggling").

**Fix:** The client must send a valid `Sec-WebSocket-Key`, and the tunnel only opens when the backend returns the matching `Sec-WebSocket-Accept`. Non-101 responses now drop hop-by-hop and HSTS headers like the HTTP proxy does.

**Tests:** `TestWebSocketTunnelRequiresValidHandshake`, `TestWebSocketNonUpgradeResponseDropsHopByHopHeaders`.

### GB-17: A panic in an SSH or Minecraft handler crashes the process

**Severity:** Low (defense in depth; no panic was found).
**Location:** `internal/tcpguard/ssh.go:330`

`net/http` recovers handler panics, but the raw TCP goroutines for SSH, Minecraft, and the limbo reader did not. One panic while parsing attacker input would have terminated Gymbag and every site behind it.

**Fix:** `recoverConnPanic` contains and logs panics per connection.

**Test:** `TestRecoverConnPanicContainsPanics`.

### GB-18: Threat feeds accepted any prefix

**Severity:** Low (availability).
**Location:** `internal/intel/parser.go:134`

Feed entries were accepted as-is. One bad or tampered update containing `0.0.0.0/0` would flag every visitor; with `ip_security_action block`, that blocks everyone. Lists such as FireHOL level1 contain bogons (`10.0.0.0/8`, `127.0.0.0/8`), which flagged LAN clients, Tailscale (`100.64.0.0/10`), and a reverse proxy in front of Gymbag.

**Fix:** `SanitizeFeedPrefixes` drops prefixes broader than /8 (IPv4) or /16 (IPv6), and entries overlapping loopback, private, link-local, CGNAT, multicast, or reserved ranges. It applies to downloaded feeds and the disk cache. Custom rules are unaffected.

**Test:** `TestSanitizeFeedPrefixesDropsBroadAndNonPublicEntries`.

### GB-19: Cleared clients skipped rate limiting on verify-rule paths

**Severity:** Low.
**Location:** `internal/waf/rules.go`

Custom rules run before the rate limiter. A `verify` rule returned *Allow* for clients holding a clearance, so they bypassed rate limiting and threat intel on every path the rule covered. Solving one cheap challenge gave a bot an unlimited request rate.

**Fix:** A cleared client (or CORS preflight) passes the `verify` rule but continues down the chain, so rate limiting and threat intel still apply.

**Test:** `TestVerifyRuleDoesNotExemptClearedClientsFromRateLimit`.

### GB-20: Redis rate-limit key could lose its expiry

**Severity:** Low.
**Location:** `internal/store/redis.go:241`

`INCR` and `EXPIRE` are separate commands. If the `EXPIRE` after the first `INCR` was lost, the key never expired and that client stayed rate-limited forever.

**Fix:** Every 64th increment checks `TTL` and restores a missing expiry.

**Test:** `TestRedisIncrementRepairsKeyWithoutExpiry`.

### GB-21: Custom mascot assets served as active documents

**Severity:** Low.
**Location:** `internal/waf/mascot.go:23`

Custom mascots may be SVGs, and they are served from every protected site's origin under `/.waf/assets/`. Opened directly, an SVG is a document that can run script in that origin.

**Fix:** Asset responses (gateway and verify portal) carry `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; ... sandbox`. Loading them as `<img>` still works. Asset URLs now hash a version tag together with the content. A browser may still hold a response cached before this fix (`max-age=86400`, without the CSP), and the new URLs can't match it.

**Tests:** `Test429And403PagesServeMascotAssetSuccessfully` (gateway) and `TestSharedPortVerifyPortalCustomMascotAndAssets` (verify portal) compare the complete policy, and `TestMascotAssetNamesDifferFromUnsandboxedReleases` checks the new URLs.

### GB-22: Secrets in world-readable generated configs

**Severity:** Low.
**Location:** `internal/cli/init.go:1119`

`gymbag init` can write the EAB HMAC key and a Redis URL with password into the config with mode `0644`. The packaged systemd units use `DynamicUser=yes`, which can only read world-readable configs, so changing the mode would break them.

**Mitigation:** `init` now warns when the config contains secrets and points to `/etc/gymbag/.env` (mode `0600`, read by systemd as root through `EnvironmentFile=`) with the matching `GYMBAG_*` variables.

**Test:** `TestInitSecurityWarnings`.

### GB-23: Gymbagfile formatter dropped `secret`

**Severity:** Low (functional with a security side effect).

The Gymbagfile formatter used by `gymbag config set/unset` parsed `secret` but never wrote it back. Editing the config silently fell back to the generated secret, invalidating all clearances.

**Fix:** The formatter writes `secret` and the new `admin_token`, and quotes values that contain a backslash, which the tokenizer would otherwise read as an escape.

**Tests:** `TestAdminTokenFromGymbagfileEnvAndFormat`, `TestFormatKeepsBackslashesInCredentials`.

### GB-24: Installer allowed HTTPS downgrade

**Severity:** Low.
**Location:** `install.sh` (`curl_get`, `download_file`)

`curl` followed redirects to any protocol. So do GNU Wget, BusyBox wget, and FreeBSD `fetch`, which the installer falls back to when curl is missing. An HTTPS release server that redirects to plain HTTP lets a network attacker replace the archive and its checksum. With an HTTPS release URL (the default), the installer handles each tool as follows:

- `curl` runs with `--proto '=https' --tlsv1.2`.
- Wget2 runs with `--https-only`.
- GNU and BusyBox wget run with `-S`, and `fetch` with `-v`, all in the C locale so wget's own messages stay in English. Their response logs are checked afterwards (`https_log_ok`): every `Location` header, wget's request lines, and fetch's `requesting` lines must stay on HTTPS. A download that was redirected away from HTTPS, or whose log shows no response, is deleted and the install stops. Nothing is printed or installed before the check, and when a download fails, the tool's own error is shown.

A non-HTTPS `--base-url` prints a warning. `docs/public/install.sh` is kept identical, which the docs workflow checks. The wget and fetch paths were added after Codex reviewed the first version, which only covered curl.

**Test:** `TestInstallScriptWgetRejectsRedirectsOffHTTPS` (GNU Wget against an HTTPS server that redirects to HTTP).

### GB-25: Release binaries built with a vulnerable Go toolchain

**Severity:** High. Every released binary can be crashed or exhausted remotely through its public listeners.
**Location:** `go.mod` (`go 1.27.0`), installed by `actions/setup-go` in `release.yml`

`go.mod` declared `go 1.27.0`. `release.yml` installs exactly that version (`go-version-file: go.mod`) before `go build`, so the release archives, which `install.sh` downloads, were built with Go 1.27.0. `govulncheck` reports 13 standard-library vulnerabilities in it that are reachable from Gymbag, all fixed in Go 1.27.2 to 1.27.4. They include:

- HTTP/1 and HTTP/2 server crashes (GO-2026-6859, GO-2026-6617)
- HTTP/2 memory exhaustion through trailers (GO-2026-6603) and CPU exhaustion through repeated window changes (GO-2026-6611)
- HTTP/1 connection desynchronization after a 2xx CONNECT response (GO-2026-6613)
- unbounded `Range` header parsing (GO-2026-6609) and a MIME header memory-limit bypass (GO-2026-6608)

Container images (`golang:1.27-alpine`) and the Nix package (nixpkgs Go) already build with newer patch releases, so they were not affected.

The local scan used the Nix toolchain (Go 1.27.4) and missed this. The new `CI` workflow found it: its `govulncheck` step runs on the toolchain `setup-go` installs from `go.mod`, the same one releases use.

**Fix:** `go.mod` requires `go 1.27.4`, the oldest release without vulnerabilities in the Go vulnerability database that are reachable from Gymbag. A builder with an older toolchain gets a newer one automatically (`GOTOOLCHAIN=auto`) or a clear error (`GOTOOLCHAIN=local`) instead of a silently vulnerable binary.

Go 1.27.5, released 2026-12-08 after the first version of this fix, adds security fixes that the vulnerability database doesn't list yet, so `govulncheck` can't flag them:

- `encoding/json`: CVE-2026-97050, where decoding can use CPU and memory out of proportion to the input. Gymbag decodes untrusted JSON in the verify portal and the WAF challenge endpoints.
- HTTP/2 trailer handling.
- `mime` and `mime/multipart`.

`go.mod` therefore also selects `toolchain go1.27.5`. setup-go installs the version on the `go` line, and the go command then switches to the `toolchain` release, so CI and release builds use Go 1.27.5. CI prints the version it uses. The Nix package builds with nixpkgs Go, which is still 1.27.4 on nixos-unstable while the 1.27.5 update is in staging. Raise the `go` line to 1.27.5 once nixpkgs has it.

Binaries released so far are affected, so a new release should follow. When `govulncheck` in CI reports new standard-library fixes, raise the `go` and `toolchain` lines again.

### GB-26: Servlet traversal segments ride the ACME allow rule

**Severity:** Medium when the backend is a servlet container (Tomcat, Jetty, Spring, Undertow).
**Location:** `internal/waf/policy.go` (`hasTraversalFast`, and the `PrefixAllowRule` for `/.well-known/acme-challenge/`)

The WAF lets every path under `/.well-known/acme-challenge/` through before rate limiting, custom rules, and proof of work, so certificate authorities can reach HTTP-01 challenges. Paths that aren't a known challenge token are proxied to the backend. The shape rule's traversal check only rejected segments that are exactly `..`, but servlet containers drop `;parameters` and read `..;` as `..`.

**Impact:** `/.well-known/acme-challenge/..;/..;/admin` passed the WAF untouched and reached a Tomcat, Jetty, or Spring backend as `/admin`. That skipped proof of work, rate limiting, and block rules. Forward auth still applied, because auth matching resolves the path first (GB-03). This was found while following up on the review of GB-03.

**Fix:** The shape rule treats a `..;params` segment like `..` and rejects the request, in both the raw and the decoded path.

**Test:** `TestShapeRuleRejectsServletDotDotSegments`.

---

## Design limitations and recommendations

These are not code defects that can be patched. They are properties of the design or operator decisions. Each one is documented, and where possible Gymbag now warns about it.

| ID | Topic | Notes and recommendation |
| :--- | :--- | :--- |
| D-01 | **Proof of work is a cost, not authentication** | Difficulty ≤ 5 (≤ 2^20 hashes) takes milliseconds in native code. Verify levels 1–3 rely on User-Agent, IP lists, and banners, all of which a determined bot controls. Gymbag slows down and filters bulk abuse; protect anything sensitive with real authentication (forward auth). |
| D-02 | **SSH/Minecraft backends see `127.0.0.1`** | TCP relaying hides client addresses. sshd `Match Address`, `AllowUsers user@host`, `authorized_keys from=`, fail2ban/sshguard, and Minecraft `ban-ip` stop working. `gymbag init` now warns and the SSH/Minecraft guide documents it. Future work: PROXY protocol v2 toward Minecraft backends (Paper and Velocity support it). |
| D-03 | **Visitor IPs sent to third parties by default** | `ip_reputation` and `vpn_detection` (both default **on**) send every new client IP to Shodan InternetDB, StopForumSpam, ipquery.io, and ipapi.is. Under GDPR and similar laws an IP address is personal data. Document this for operators, or consider defaulting to off. |
| D-04 | **Admin API uses plain HTTP** | Keep it on loopback; Gymbag warns otherwise. Future work: a Unix-socket listener with file-permission access control, or TLS. |
| D-05 | **Clearances cannot be revoked individually** | Clearance cookies are stateless HMAC tokens bound to IP and host and valid until expiry (default 24 h). Rotating `secret` revokes all of them. |
| D-06 | **Release artifacts are not signed** | `checksums.txt` detects corruption but comes from the same release. Add Sigstore/cosign signing or GitHub artifact attestations (`actions/attest-build-provenance`) and verify them in `install.sh`. |
| D-07 | **Container hardening** | Pin base images (`golang:1.27-alpine`, `alpine:3.21`, `redis:8-alpine`) by digest. Set a Redis password (`requirepass`) in `compose.yaml`; it is only on the internal network today, but any container on that network can forge SSH/Minecraft clearances in Redis. |
| D-08 | **No server-wide body read/write timeouts** | `ReadHeaderTimeout` is set, but request bodies stream to upstreams without a deadline, so a slow client holds a goroutine and an upstream connection. Normal for streaming proxies; consider per-route body limits for upload endpoints. |
| D-09 | **Verify portal has no rate limit** | 8-character tokens give 40 bits. A guessed token only lets the guesser clear the *ticket owner's* IP, so this gives nothing to an attacker. |
| D-10 | **Global limbo cap** | At most 256 concurrent Minecraft limbo sessions. A flood falls back to the disconnect prompt (degraded experience, not a bypass). |
| D-11 | **Default rules are root-anchored** | `/.env` and `/.git/*` match only at the site root; `/app/.env` is not covered. Nested matching would block legitimate Git forge URLs (e.g. raw `.env.example` files). Add site-specific rules when apps live in subdirectories. |
| D-12 | **Auth header values in `GET /api/v1/config`** | Forward-auth `headers` values and credentials embedded in upstream URLs are returned unredacted to authenticated admins, who can change the config anyway. |
| D-13 | **Translated docs** | The es, ja, ko, zh, and zh-TW docs now describe the Admin API token and its sources, `;parameters` matching, and the SSH/Minecraft security notes. No native speaker has reviewed these translations yet. |
| D-14 | **Go drops `Connection: close, X-...`** | `http.ReadResponse` deletes the whole `Connection` header when it contains `close`, so an upstream response header listed next to `close` is relayed to the client (the same limitation as `httputil.ReverseProxy`). Negligible impact. |

## Automated scanning

| Tool | Result |
| :--- | :--- |
| `govulncheck` v1.10.0 | No known vulnerabilities with Go 1.27.4 or 1.27.5. With Go 1.27.0, which `go.mod` named and release builds used, it reports 13 reachable standard-library vulnerabilities (GB-25). The database doesn't list the Go 1.27.5 fixes yet. |
| `go vet` | Clean |
| `go test -race ./...` | All 15 packages pass, including the formerly flaky `TestHTTPOnlyDisabledAutoSSLRuntime` (8/8 runs) |
| `gosec` v2.30.0 | 114 findings on the audited revision (115 after the fixes), all triaged; none are vulnerabilities beyond the issues above. Most are operator-supplied paths (G304), documented file modes (G301/G306), `exec.Command` without a shell (G204), MD5/DES/SHA-1 needed for Minecraft offline UUIDs and legacy encrypted PEM keys (G401/G501), the explicit `insecure_skip_tls` opt-in (G402), and bounded integer conversions in packet builders (G115). |
| `actionlint` + `shellcheck` | Workflows clean (only existing style notes); `install.sh` clean |

## Upgrade notes for operators

These fixes change behavior. Release notes should mention them:

1. **The Admin API requires a bearer token.** Scripts must send `Authorization: Bearer $(cat <cert_dir>/admin_token)`, or the operator sets `admin_token` / `GYMBAG_ADMIN_TOKEN`. `gymbag console` handles this automatically; use `--token-file` when it runs with a different `cert_dir` (e.g. `sudo gymbag console --token-file /var/lib/gymbag/certs/admin_token`).
2. **`secret` and `admin_token` must be at least 16 characters.** Remove a short `secret` to let Gymbag generate a strong one. Note that rotating it invalidates existing clearances.
3. **Invalid `defaults` are now an error** instead of being silently replaced.
4. **Plain OPTIONS requests are challenged.** Only CORS preflights pass without clearance, and they get headers but no body.
5. **Static routes no longer serve dotfiles** (except `/.well-known`) or follow symlinks that leave `root`.
6. **WebSocket clients must send a valid `Sec-WebSocket-Key`.** All RFC 6455 clients already do.
7. **Path parameters count both ways.** `/admin;x/users` now matches `/admin/*` routes and rules, while `/public;x/secret` no longer gets a `/public/*` auth exception. Requests whose two readings select differently configured routes get `400`, and `..;` segments are rejected with `403`.
8. **`gymbag init -t ssh` binds sshd to `127.0.0.1`.** sshd is then only reachable through Gymbag. Keep a second session open while changing it (as already advised); the original config is backed up as `sshd_config.gymbag.bak`. Remove any `ListenAddress` that an included drop-in adds and reload sshd; `gymbag init` warns about them.
9. **Client-supplied `Forwarded`, `X-Original-URL`, `X-Forwarded-Ssl/Port/Prefix/...`, and underscore variants of protected headers are dropped.** Client-IP headers such as `CF-Connecting-IP` are kept only from `trusted_proxies`.
10. **Building from source needs Go 1.27.4 or newer** (GB-25); with the default `GOTOOLCHAIN=auto`, the go command fetches and uses Go 1.27.5. Release binaries built before this change used Go 1.27.0 and should be replaced by a new release.
11. **Secret and token files must be private.** If other users can access `<cert_dir>/secret` or `<cert_dir>/admin_token` and Gymbag can't restrict the file to `0600` (for example a root-owned `0644` file), Gymbag refuses to start. Make the file owned by the user Gymbag runs as, with mode `0600`.
12. **WebSocket upgrades must use GET.** Other methods with upgrade headers are handled as ordinary requests.
13. **Without curl, the installer checks where wget and fetch were redirected.** An HTTPS download that ends up on plain HTTP fails.
14. **`copy_headers` can't map onto headers the forwarder removes or sets itself** (hop-by-hop headers, `Host`, `Content-Length`, `X-Forwarded-For/Host/Proto`, `X-Real-Ip`). Such a mapping never reached the backend and is now a config error.
