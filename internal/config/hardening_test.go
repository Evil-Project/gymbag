package config

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestRedactedMasksAdminTokenAndRedisPassword(t *testing.T) {
	cfg := Default()
	cfg.AdminToken = "admin-token-0123456789"
	cfg.RedisURL = "redis://default:hunter2-redis-password@redis:6379/0"
	cfg.Secret = "clearance-secret-0123456789"

	red := cfg.Redacted()
	raw, err := json.Marshal(red)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"admin-token-0123456789", "hunter2-redis-password", "clearance-secret-0123456789"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("redacted config still contains %q: %s", leaked, raw)
		}
	}
	if red.RedisURL != "redis://default:***REDACTED***@redis:6379/0" {
		t.Fatalf("unexpected redacted redis URL %q", red.RedisURL)
	}
	if !IsRedactedURL(red.RedisURL) {
		t.Fatal("IsRedactedURL must recognize a redacted Redis URL")
	}
	if cfg.RedisURL != "redis://default:hunter2-redis-password@redis:6379/0" || cfg.AdminToken != "admin-token-0123456789" {
		t.Fatal("Redacted must not modify the original config")
	}
	if got := RedactURLPassword("redis://redis:6379/0"); got != "redis://redis:6379/0" {
		t.Fatalf("URL without a password changed: %q", got)
	}
}

func TestAdminTokenFromGymbagfileEnvAndFormat(t *testing.T) {
	cfg, err := ParseCaddyfile(`{
    admin 127.0.0.1:2019
    admin_token "gymbagfile admin token 0123"
    secret gymbagfile-clearance-secret-0123
}

app.example.com {
    reverse_proxy :3000
}
`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminToken != "gymbagfile admin token 0123" {
		t.Fatalf("admin_token not parsed: %q", cfg.AdminToken)
	}

	// The formatter keeps both secrets instead of silently dropping them on `gymbag config set`.
	formatted := FormatConfig(cfg)
	reparsed, err := ParseCaddyfile(formatted)
	if err != nil {
		t.Fatalf("re-parse formatted config: %v\n%s", err, formatted)
	}
	if reparsed.AdminToken != cfg.AdminToken || reparsed.Secret != cfg.Secret {
		t.Fatalf("formatter lost secrets: admin_token=%q secret=%q\n%s", reparsed.AdminToken, reparsed.Secret, formatted)
	}

	env := map[string]string{"GYMBAG_ADMIN_TOKEN": "env-admin-token-0123456789", "GYMBAG_DOMAIN": "app.example.com", "GYMBAG_UPSTREAM": ":3000"}
	envCfg, err := LoadWithEnv(LoadOptions{}, func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if envCfg.AdminToken != "env-admin-token-0123456789" {
		t.Fatalf("GYMBAG_ADMIN_TOKEN not applied: %q", envCfg.AdminToken)
	}
}

func TestShortSecretsAreRejected(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"secret", func(c *Config) { c.Secret = "changeme" }},
		{"admin_token", func(c *Config) { c.AdminToken = "admin" }},
	} {
		cfg := Default()
		tc.mutate(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), tc.name) {
			t.Fatalf("%s: expected a minimum-length error, got %v", tc.name, err)
		}
	}
	cfg := Default()
	cfg.Secret = "a-long-enough-secret"
	cfg.AdminToken = "a-long-enough-token"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("16+ character secrets must be accepted: %v", err)
	}
}

func TestInvalidDefaultsAreAnErrorNotSilentlyReplaced(t *testing.T) {
	cfg := Default()
	cfg.Defaults.Rules = []CustomRule{{Name: "block-ssh-scanners", Action: "block", IPs: []string{"not-an-ip"}}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "defaults") {
		t.Fatalf("invalid defaults must fail validation, got %v", err)
	}

	// Unset defaults still get the built-in values.
	empty := Default()
	empty.Defaults = SiteWAFConfig{}
	if err := empty.Validate(); err != nil {
		t.Fatalf("empty defaults must validate: %v", err)
	}
	if !reflect.DeepEqual(empty.Defaults, DefaultSiteWAFConfig()) {
		t.Fatalf("empty defaults not filled: %+v", empty.Defaults)
	}

	partial := Default()
	partial.Defaults = SiteWAFConfig{VerifyLevel: VerifyLevelSuspiciousAndAI}
	if err := partial.Validate(); err != nil {
		t.Fatalf("partial defaults must validate: %v", err)
	}
	if partial.Defaults.VerifyLevel != VerifyLevelSuspiciousAndAI || partial.Defaults.Difficulty != 4 || partial.Defaults.RateLimit != 240 {
		t.Fatalf("partial defaults not completed: %+v", partial.Defaults)
	}
}

func TestForwardAuthWithUnbuildableEndpointFailsValidation(t *testing.T) {
	a := &ForwardAuthConfig{URL: "http://authelia:9091", URI: "/api/authz/%zz"}
	if err := a.Validate(); err == nil {
		t.Fatal("an auth uri that cannot be parsed must fail validation instead of disabling auth")
	}
}

func TestCanonicalMatchPathDropsPathParameters(t *testing.T) {
	cases := map[string]string{
		"/admin;jsessionid=1/users": "/admin/users",
		"/admin;/users":             "/admin/users",
		"/public/..;/admin/users":   "/admin/users",
		"/public;x/..;/admin/":      "/admin/",
		"/a;b":                      "/a",
		"\\admin;x\\users":          "\\admin;x\\users", // not a path ("/"-prefixed) -> unchanged
		"/plain/path":               "/plain/path",
	}
	for in, want := range cases {
		if got := CanonicalMatchPath(in); got != want {
			t.Fatalf("CanonicalMatchPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := CanonicalPath("//api/cart;jsessionid=1"); got != "/api/cart;jsessionid=1" {
		t.Fatalf("CanonicalPath must keep path parameters, got %q", got)
	}
}

// The password placeholder must only replace the password: a username that happens to look like an internal
// placeholder stays as it is, and IsRedactedURL still recognizes the result.
func TestRedactURLPasswordOnlyMasksThePassword(t *testing.T) {
	for raw, want := range map[string]string{
		"redis://:pw@host:6379/0":                       "redis://:***REDACTED***@host:6379/0",
		"redis://GYMBAGREDACTEDPASSWORD:pw@host:6379/0": "redis://GYMBAGREDACTEDPASSWORD:***REDACTED***@host:6379/0",
		"rediss://us%40er:p%40ss@host/1":                "rediss://us%40er:***REDACTED***@host/1",
		"redis://user:pw@[::1]:6379":                    "redis://user:***REDACTED***@[::1]:6379",
		"redis://user:pw@":                              "redis://user:***REDACTED***@",
	} {
		got := RedactURLPassword(raw)
		if got != want || !IsRedactedURL(got) {
			t.Errorf("RedactURLPassword(%q) = %q, want %q", raw, got, want)
		}
	}
}

// Formatting a config must keep backslashes in credentials: the tokenizer treats a bare '\' as an escape.
func TestFormatKeepsBackslashesInCredentials(t *testing.T) {
	cfg := Default()
	cfg.AdminToken = `abcdefghijklmnop\qrst\`
	cfg.Secret = `clearance\secret-0123456789`
	formatted := FormatConfig(cfg)
	reparsed, err := ParseCaddyfile(formatted)
	if err != nil {
		t.Fatalf("re-parse formatted config: %v\n%s", err, formatted)
	}
	if reparsed.AdminToken != cfg.AdminToken || reparsed.Secret != cfg.Secret {
		t.Fatalf("formatter changed credentials: admin_token=%q secret=%q\n%s", reparsed.AdminToken, reparsed.Secret, formatted)
	}
}

// Clients send the Admin API token in a header, which drops surrounding whitespace and can't carry control
// characters, so such tokens are trimmed or rejected instead of locking every client out.
func TestAdminTokenWhitespaceAndControlCharacters(t *testing.T) {
	cfg := Default()
	cfg.AdminToken = "  padded-admin-token-0123456789 \t"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if cfg.AdminToken != "padded-admin-token-0123456789" {
		t.Fatalf("admin_token not trimmed: %q", cfg.AdminToken)
	}
	for _, bad := range []string{"admin-token-0123456789\x00", "admin-token\n0123456789", "  short-token  "} {
		cfg := Default()
		cfg.AdminToken = bad
		if err := cfg.Validate(); err == nil {
			t.Errorf("Validate accepted admin_token %q", bad)
		}
	}
}

// A redis_url that net/url can't parse must not reach GET /api/v1/config with its password.
func TestRedactURLPasswordMasksUnparseableURLs(t *testing.T) {
	for raw, want := range map[string]string{
		"redis://:secret%zz@localhost:6379":  "redis://:***REDACTED***@localhost:6379",
		"redis://user:pa/ss@host:6379/0":     "redis://user:***REDACTED***@host:6379/0",
		"rediss://user:pa:ss%@host:6379?x=1": "rediss://user:***REDACTED***@host:6379?x=1",
	} {
		if _, err := url.Parse(raw); err == nil {
			t.Fatalf("%q parses; the test needs an unparseable URL", raw)
		}
		got := RedactURLPassword(raw)
		if got != want || !IsRedactedURL(got) || strings.Contains(got, "secret") || strings.Contains(got, "pa/ss") {
			t.Errorf("RedactURLPassword(%q) = %q, want %q", raw, got, want)
		}
	}
}

// Sending back a URL from GET /api/v1/config with an edited host must keep the edit and the current password, also
// when the client re-encoded the marker; an edit whose password can't be carried over is an error, not dropped.
func TestRestoreRedactedURLPassword(t *testing.T) {
	current := "redis://default:hunter2%40x@old-redis:6379/0"
	for _, submitted := range []string{
		"redis://default:***REDACTED***@new-redis:6379/1",
		"redis://default:%2A%2A%2AREDACTED%2A%2A%2A@new-redis:6379/1",
	} {
		if !IsRedactedURL(submitted) {
			t.Fatalf("IsRedactedURL(%q) = false", submitted)
		}
		got, err := RestoreRedactedURLPassword(submitted, current)
		if err != nil || got != "redis://default:hunter2%40x@new-redis:6379/1" {
			t.Fatalf("RestoreRedactedURLPassword(%q) = %q, %v", submitted, got, err)
		}
	}
	unparseable := "redis://:p%zz@old-redis"
	if got, err := RestoreRedactedURLPassword(RedactURLPassword(unparseable), unparseable); err != nil || got != unparseable {
		t.Fatalf("an unchanged masked URL must keep the current one, got %q, %v", got, err)
	}
	if got, err := RestoreRedactedURLPassword("redis://:***REDACTED***@new-redis", unparseable); err == nil {
		t.Fatalf("an edit that can't keep the password must fail, got %q", got)
	}
	if IsRedactedURL("redis://user:other@host") || IsRedactedURL("redis://host") {
		t.Fatal("IsRedactedURL matched a URL without the marker")
	}
}

// A copy_headers mapping onto a header the forwarder removes or overwrites could never reach the backend.
func TestCopyHeadersRejectsReservedDestinations(t *testing.T) {
	for _, entry := range []string{"Remote-User>X-Forwarded-For", "Remote-User>Connection", "Allowed>Host", "X-Real-Ip"} {
		a := &ForwardAuthConfig{Provider: "forward_auth", URL: "http://auth:9000/verify", CopyHeaders: []string{entry}}
		if err := a.Validate(); err == nil {
			t.Errorf("copy_headers %q was accepted", entry)
		}
	}
	ok := &ForwardAuthConfig{Provider: "forward_auth", URL: "http://auth:9000/verify", CopyHeaders: []string{"Remote-User", "Allowed-Uri>X-Original-Url"}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid copy_headers rejected: %v", err)
	}
}

// strip_prefix must remove the prefix from the same reading of the path that matched the route: "/api;x/v1/cart" is
// "/api/v1/cart" to a servlet container, so on the prefix "/api/v1" it is forwarded as "/cart", not unstripped.
func TestApplyStripPrefixIgnoresPathParametersInThePrefix(t *testing.T) {
	for _, tc := range []struct{ path, prefix, want string }{
		{"/api;x/v1/cart;jsessionid=1", "/api/v1", "/cart;jsessionid=1"},
		{"/API;x/V1", "/api/v1", "/"},
		{"/api;x/v1/", "/api/v1/", "/"},
		{"/api/cart;jsessionid=1", "/api", "/cart;jsessionid=1"},
		{"/api;x", "/api/v1", "/api;x"},
		{"/apix;y/v1/cart", "/api/v1", "/apix;y/v1/cart"},
	} {
		if got := ApplyStripPrefix(tc.path, tc.prefix); got != tc.want {
			t.Errorf("ApplyStripPrefix(%q, %q) = %q, want %q", tc.path, tc.prefix, got, tc.want)
		}
	}
}
