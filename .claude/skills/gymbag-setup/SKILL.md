---
name: gymbag-setup
description: Configure, validate, or deploy Gymbag natively or with Docker or Compose. Use for first runs, existing Gymbagfile changes, proxy upstreams, ports, TLS, SSH or Minecraft gateway setup, and container connectivity problems in this project. Not for changing Go code, general Docker tutorials, or configuring Claude Code.
argument-hint: "[native|docker] [target OS, domain, upstream, constraints]"
user-invocable: true
---

# Set up Gymbag

Treat `$ARGUMENTS` as requirements, not shell commands. Work from the project root. Follow the checked-out `README.md`, `Gymbagfile`, and CLI help for the installed version. For Docker also inspect `Dockerfile` and `compose.yaml`.

## Capabilities

Prepare or update a configuration, validate it, and optionally start and check the gateway. For a request to run tests or develop new features, use the project's development workflow instead.

## How to Use

```text
/gymbag-setup native Windows localhost to port 3000, instructions only
/gymbag-setup docker local HTTPS to my host app on port 5173, validate only
```

## Input Requirements

1. Distinguish this machine from a requested deployment target. Detect local OS, CPU, shell, installed Gymbag version, available Go/Docker tooling and occupied listener ports with read-only checks. For a different host, give target-specific commands rather than changing this one. Use PowerShell syntax on Windows and POSIX commands on Unix; treat WSL as its own environment.
2. Respect the requested mode. If unspecified, follow an existing deployment, otherwise prefer an available native binary or working Docker engine. Ask if the choice changes persistence or exposure. Determine the protocol, hostname, backend address **as seen by Gymbag**, local vs public access, and whether to start or just configure. Ask only for missing decisions; don't assume the sample port is the user's app.
3. Inspect existing config paths, mounts, and relevant variable names without displaying secrets. Without `-c`, check `gymbag.json`, `Gymbagfile`, then `Caddyfile`. Check overrides in the working directory's `.env` and process environment: flags override `GYMBAG_*`, which override the file. Use explicit paths throughout.
4. For instructions only, give commands without writing files. Otherwise create a new config or make minimal requested edits, preserving unrelated sites and rules. Back up existing configs privately before replacement. Never force initialization, print tokens, commit credentials, or disable protection to make a check pass. Keep admin off or loopback with bearer authentication.

## Native

Use the existing compatible binary, or select a matching official release from the README (Linux, macOS, Windows, FreeBSD, OpenBSD, NetBSD; amd64/arm64). Check availability for the actual OS/CPU. For a source build check `go.mod` and `go version`, then `go build -o ./gymbag ./cmd/gymbag` (Windows: `go build -o .\gymbag.exe ./cmd/gymbag`). Choose a fresh output path if occupied. If unsupported, offer a compatible Linux container host or explain the blocker; don't promise universal support.

Example for a **new** local web config, backend on port 3000. Substitute the actual binary (PowerShell: `.\gymbag.exe`), paths and ports:

```sh
./gymbag init -d localhost -u http://127.0.0.1:3000 -l 3 --bind 127.0.0.1 --http-port 8080 --https-port 8443 --no-auto-hosts -o gymbag.json
./gymbag validate -c gymbag.json
./gymbag run -c gymbag.json
```

Run the last command only if startup was requested and validation passed. For an existing file skip `init`. For a new text config use `--format gymbagfile -o Gymbagfile` instead of JSON. Prefer unprivileged ports for development. For persistent services check `gymbag service` help and the target's actual service manager; don't assume systemd.

## Docker

Check `docker version`, Linux container support, image architecture and `docker compose version`. No host Go installation is needed. Prefer the repository Compose stack with Redis unless the user wants standalone Docker.

- The sample `localhost:5173` points inside the container. For a host app use `http://host.docker.internal:3000` with the actual port (Compose adds `host-gateway`); verify the backend accepts connections from that gateway. For a sibling use its service DNS name and container port on a shared network. Don't expose the backend publicly to fix routing.
- The image runs as UID 10001. Mount a readable file at `/app/Gymbagfile:ro` and persist writable `/app/certs`. For another path change both the mount and `run -c` command: the image CMD explicitly selects `/app/Gymbagfile`. Don't bake secrets into the image; the Dockerfile copies the root Gymbagfile.
- Stock Compose publishes 80/443 on all interfaces. For local use create a private copy alongside `compose.yaml`, **replace** those mappings with `127.0.0.1:8080:8080` and `127.0.0.1:8443:8443`, set service environment `GYMBAG_HTTP_PORT=8080` and `GYMBAG_HTTPS_PORT=8443`, and keep `GYMBAG_BIND=0.0.0.0` inside. Use `-f <copy>` consistently. Avoid merging extra mappings with the public defaults.
- With the selected file, run in order, stopping on failure: `docker compose -f compose.yaml config -q`, `docker compose -f compose.yaml build gymbag`, `docker compose -f compose.yaml run --rm --no-deps gymbag validate -c /app/Gymbagfile`. For a prebuilt image use a verified compatible tag of `ghcr.io/evil-project/gymbag` instead of building. Only when requested start with `docker compose -f compose.yaml up -d --no-build` and inspect `ps` and redacted logs.
- Standalone: adapt the README `docker run` example with the same networking, bind scope, environment and volumes. Use an absolute quoted host file path. First run `docker run --rm <mounts-and-env> <image> validate -c /app/Gymbagfile` without publishing ports, then use the same inputs with the approved port mappings and `run -c /app/Gymbagfile`. Don't assume Redis exists outside Compose.

## Sensitive changes and verification

- Confirm before privileged installs, service changes, public exposure, firewall edits, hosts edits or CA trust changes. For public HTTPS verify DNS and inbound 80/443 for HTTP-01 before starting. For local TLS use the generated root CA for per-request verification rather than bypassing TLS checks.
- For SSH or Minecraft read the matching README section and `init` help **before generation**. SSH init can move sshd and alter firewall rules: require explicit approval, a tested alternate access path and rollback steps. Minecraft init can rewrite `server.properties` or manage a JAR: back up properties and confirm backend ownership and Java requirements. Prefer native for host management; never grant a container privileged host access. Check gateway and verification portal ports separately.
- After startup check the actual listener and, for web sites, request `/.waf/v1/session` with the configured hostname and TLS port. Check a normal proxied page separately: a challenge can be expected and doesn't prove backend reachability. For SSH/Minecraft verify the portal and user-authorized client connection without closing existing sessions.
- Report mode, target, changed paths, effective listeners, validation and runtime results separately, and exact start/stop and rollback commands. Preserve volumes on stop. If tooling or access is missing, identify unrun checks and give the next command.

## Routing examples

- “Set up Gymbag on Windows without Docker for localhost:3000” → native PowerShell, local ports, validate.
- “Why does this Compose proxy give 502 for my laptop app?” → inspect upstream reachability before editing.
- “Implement a new Gymbagfile directive in Go” → source development, not this skill.
