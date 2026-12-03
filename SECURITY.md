# Security Policy

Gymbag sits in front of other services as a TLS-terminating reverse proxy, WAF, and authentication gate, so a bug in Gymbag can expose everything behind it. Thank you for helping keep it and its users safe.

## Supported versions

Gymbag is pre-1.0. Security fixes land on `main` and ship in the next release, and only the latest release receives fixes. Please make sure you can reproduce an issue on the latest release or on `main` before reporting it.

## Reporting a vulnerability

**Please do not report security vulnerabilities through public GitHub issues, pull requests, or discussions.**

Report them privately through GitHub's private vulnerability reporting instead:

<https://github.com/Evil-Project/gymbag/security/advisories/new>

Please include as much of the following as you can:

- The Gymbag version or commit, and how it was installed (release binary, package, container, Nix, or source build)
- The relevant part of your configuration (`gymbag.json` or `Gymbagfile`), with secrets removed
- Step-by-step reproduction, such as the exact requests sent (`curl --path-as-is ...` or raw HTTP)
- What happened, what you expected, and the impact (for example, which check is bypassed or what data is exposed)

The maintainers will work with you in the private advisory to confirm the issue, prepare a fix, and agree on a disclosure date. When the fix is released, the advisory is published with credit to you, unless you prefer to stay anonymous.

## Scope

In scope is anything that lets a remote client get around a protection Gymbag is configured to provide, or attack Gymbag itself, for example:

- Bypassing the proof-of-work challenge, clearance cookies, or WAF rules without doing the intended work
- Bypassing forward authentication (Authelia / `forward_auth`) or route, path, or host matching
- Path traversal or unintended file disclosure from static file routes
- Open redirects, header injection, request smuggling, or cache poisoning through the gateway
- Bypassing the SSH or Minecraft verification gates
- TLS, ACME, or certificate handling flaws
- Reaching the admin API without the intended access, or crashes and unbounded resource use triggered by a single client

Generally out of scope:

- Issues that require control over Gymbag's configuration files, CLI arguments, environment, or admin API, since these are trusted operator inputs
- The documented risk of explicit opt-ins such as `insecure_skip_tls` or `cookie_secure false`
- Findings that only affect test code (`*_test.go`), which is not built into the Gymbag binary
- Volumetric denial of service that simply exceeds the host's bandwidth or CPU
