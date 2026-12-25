package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gymbag/internal/config"
)

// hardeningRuntime builds a runtime whose upstream and forward-auth calls are captured in memory.
type hardeningRuntime struct {
	rt *Runtime

	mu            sync.Mutex
	upstreamCalls int
	upstreamHdrs  http.Header
	upstreamURI   string
	upstreamBody  string
	authCalls     int
	authAllow     bool
}

func newHardeningRuntime(t *testing.T, mutate func(*config.Config), optFns ...func(*RuntimeOptions)) *hardeningRuntime {
	t.Helper()
	cfg := config.Default()
	cfg.Secret = "hardening-test-secret-0123456789"
	cfg.TLS.Mode = "selfsigned"
	cfg.TLS.CertDir = t.TempDir()
	cfg.Intel.IPSecurity = false
	cfg.Intel.LiveReputation = false
	cfg.Intel.AIIPList = false
	cfg.Intel.VPNDetection = false
	if mutate != nil {
		mutate(&cfg)
	}
	h := &hardeningRuntime{upstreamBody: "SECRET-UPSTREAM-CONTENT"}
	authClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		h.mu.Lock()
		h.authCalls++
		allow := h.authAllow
		h.mu.Unlock()
		if !allow {
			return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("denied"))}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Remote-User":   []string{"alice"},
				"Remote-Groups": []string{"users"},
			},
			Body: io.NopCloser(strings.NewReader("")),
		}, nil
	})}
	opts := RuntimeOptions{
		AuthHTTPClient: authClient,
		HTTPTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			h.mu.Lock()
			h.upstreamCalls++
			h.upstreamHdrs = req.Header.Clone()
			h.upstreamURI = req.URL.RequestURI()
			body := h.upstreamBody
			h.mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type":                []string{"text/html"},
					"Access-Control-Allow-Origin": []string{"https://app.example.com"},
				},
				Body: io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}
	for _, fn := range optFns {
		fn(&opts)
	}
	rt, err := BuildRuntime(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("BuildRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	h.rt = rt
	return h
}

func (h *hardeningRuntime) do(req *http.Request) *httptest.ResponseRecorder {
	if req.RemoteAddr == "" || req.RemoteAddr == "192.0.2.1:1234" {
		req.RemoteAddr = "203.0.113.50:40000"
	}
	rec := httptest.NewRecorder()
	h.rt.HTTPSHandler.ServeHTTP(rec, req)
	return rec
}

func (h *hardeningRuntime) snapshot() (int, http.Header, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.upstreamCalls, h.upstreamHdrs, h.authCalls
}

func protectedSite(domain string) config.SiteConfig {
	defOff := false
	return config.SiteConfig{
		Domain:    domain,
		Upstreams: []string{"http://backend:3000"},
		Protect:   true,
		WAF: config.SiteWAFConfig{
			VerifyLevel:  config.VerifyLevelAlways,
			DefaultRules: &defOff,
		},
	}
}

// An OPTIONS request used to skip the proof-of-work gate entirely, so a scraper could fetch any page from a backend
// that serves content regardless of the method (PHP, CGI, many frameworks' catch-all handlers).
func TestOptionsRequestsDoNotBypassProofOfWork(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{protectedSite("pow.example.com")}
	})

	req := httptest.NewRequest(http.MethodOptions, "https://pow.example.com/articles/1", nil)
	addBrowserHeaders(req)
	rec := h.do(req)
	if calls, _, _ := h.snapshot(); calls != 0 || strings.Contains(rec.Body.String(), "SECRET-UPSTREAM-CONTENT") {
		t.Fatalf("plain OPTIONS reached the upstream without proof of work (status %d, body %q)", rec.Code, rec.Body.String())
	}

	// A genuine CORS preflight still reaches the upstream for its CORS headers, but no response body leaks.
	pre := httptest.NewRequest(http.MethodOptions, "https://pow.example.com/api/items", nil)
	addBrowserHeaders(pre)
	pre.Header.Set("Origin", "https://app.example.com")
	pre.Header.Set("Access-Control-Request-Method", "PUT")
	rec = h.do(pre)
	calls, _, _ := h.snapshot()
	if calls != 1 {
		t.Fatalf("CORS preflight should reach the upstream once, got %d calls (status %d)", calls, rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("CORS preflight lost the upstream CORS headers: %+v", rec.Header())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("uncleared CORS preflight leaked an upstream body: %q", rec.Body.String())
	}
}

// A CORS "preflight" that also carries WebSocket upgrade headers used to go to the WebSocket tunnel, which always
// sends GET upstream and relays a non-101 answer in full, so an uncleared client could read GET content via OPTIONS.
func TestPreflightWithUpgradeHeadersCannotReadGETContent(t *testing.T) {
	var wsDials atomic.Int32
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{protectedSite("ws.example.com")}
	}, func(o *RuntimeOptions) {
		o.WSDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
			wsDials.Add(1)
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
					return
				}
				const body = "SECRET-UPSTREAM-CONTENT"
				_, _ = fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
			}()
			return client, nil
		}
	})
	req := httptest.NewRequest(http.MethodOptions, "https://ws.example.com/private", nil)
	addBrowserHeaders(req)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Key", "AAAAAAAAAAAAAAAAAAAAAA==")
	req.Header.Set("Sec-WebSocket-Version", "13")
	rec := h.do(req)
	if strings.Contains(rec.Body.String(), "SECRET-UPSTREAM-CONTENT") || wsDials.Load() != 0 {
		t.Fatalf("OPTIONS with upgrade headers read upstream content without proof of work (status %d, WebSocket dials %d, body %q)", rec.Code, wsDials.Load(), rec.Body.String())
	}
}

func TestOptionsBypassClosedForVerifyRulesAndThreatIntel(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		site := protectedSite("rules.example.com")
		site.WAF.VerifyLevel = config.VerifyLevelOnlyAI
		site.WAF.Rules = []config.CustomRule{{Name: "verify-everything", Action: "verify", Paths: []string{"/*"}}}
		c.Sites = []config.SiteConfig{site}
	})
	req := httptest.NewRequest(http.MethodOptions, "https://rules.example.com/private", nil)
	addBrowserHeaders(req)
	if rec := h.do(req); strings.Contains(rec.Body.String(), "SECRET-UPSTREAM-CONTENT") {
		t.Fatalf("OPTIONS bypassed a verify rule (status %d)", rec.Code)
	}
	if calls, _, _ := h.snapshot(); calls != 0 {
		t.Fatalf("OPTIONS bypassed a verify rule: %d upstream calls", calls)
	}
}

func authSite(domain string) config.SiteConfig {
	defOff := false
	return config.SiteConfig{
		Domain:    domain,
		Upstreams: []string{"http://backend:3000"},
		Protect:   false,
		WAF:       config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
		Routes: []config.RouteConfig{
			{
				Path:      "/admin/*",
				Upstreams: []string{"http://admin-backend:8080"},
				Auth:      &config.ForwardAuthConfig{Provider: "authelia", URL: "http://authelia:9091"},
			},
		},
		Auth: &config.ForwardAuthConfig{
			Provider:    "authelia",
			URL:         "http://authelia:9091",
			CopyHeaders: []string{"Remote-User", "Remote-Groups"},
			ExceptPaths: []string{"/public/*"},
		},
	}
}

// Java servlet containers drop ";params" from path segments, so "/admin;x/users" and "/public/..;/admin/users" are
// "/admin/users" to Tomcat/Jetty/Spring while route and auth matching saw a different path. Other backends keep the
// parameters, so "/public;x/secret" is not under "/public/" for them and must not get the "/public/*" exception.
func TestPathParametersCannotDodgeRouteAuth(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{authSite("auth.example.com")}
	})
	get := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://auth.example.com/", nil)
		req.URL.Path = p
		req.RequestURI = p
		addBrowserHeaders(req)
		return h.do(req)
	}
	for p, wantStatus := range map[string]int{
		// The two readings pick different routes ("/admin/*" with its own auth vs. the site upstream): refused.
		"/admin;jsessionid=1/users": http.StatusBadRequest,
		"/admin;/users":             http.StatusBadRequest,
		// "..;" is traversal to a servlet container: the WAF shape rule rejects it.
		"/public/..;/admin/users":   http.StatusForbidden,
		"/public;x/..;/admin/users": http.StatusForbidden,
	} {
		before, _, _ := h.snapshot()
		rec := get(p)
		if after, _, _ := h.snapshot(); after != before || rec.Code != wantStatus {
			t.Fatalf("%s: status %d (want %d), upstream calls %d->%d", p, rec.Code, wantStatus, before, after)
		}
	}
	// Both readings select the same route, so forward auth decides; an exception only counts if it covers both.
	for _, p := range []string{"/admin/users;jsessionid=1", "/public;x/secret", "/public;private/secret.txt"} {
		before, _, beforeAuth := h.snapshot()
		rec := get(p)
		after, _, afterAuth := h.snapshot()
		if after != before || afterAuth == beforeAuth {
			t.Fatalf("%s skipped forward auth (status %d, upstream calls %d->%d, auth calls %d->%d)", p, rec.Code, before, after, beforeAuth, afterAuth)
		}
	}
	// A parameter that keeps the path inside "/public/" either way still gets the exception.
	before, _, beforeAuth := h.snapshot()
	if rec := get("/public/page;jsessionid=1"); rec.Code != http.StatusOK {
		t.Fatalf("/public/page;jsessionid=1: status %d, want 200", rec.Code)
	}
	if after, _, afterAuth := h.snapshot(); after != before+1 || afterAuth != beforeAuth {
		t.Fatalf("/public/page;jsessionid=1: upstream calls %d->%d, auth calls %d->%d; want it served without auth", before, after, beforeAuth, afterAuth)
	}
}

// When ";parameters" change which route a path selects, Gymbag refuses the request unless both routes are configured
// the same way, since it can't know which one the backend's reading of the path belongs to.
func TestPathParametersThatChangeTheRouteAreRefused(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "routes.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes: []config.RouteConfig{
				{Path: "/api/*", StripPrefix: "/api", Upstreams: []string{"http://tomcat:8080"}},
				{Path: "/same/*", Upstreams: []string{"http://shared:8080"}},
				{Path: "/*", Upstreams: []string{"http://shared:8080"}},
			},
		}}
	})
	for p, want := range map[string]int{
		"/api;x/cart":              http.StatusBadRequest, // "/api/*" (strip_prefix) for servlets, "/*" for others
		"/same;x/page":             http.StatusOK,         // "/same/*" and "/*" proxy the same way
		"/api/cart;jsessionid=ABC": http.StatusOK,
	} {
		req := httptest.NewRequest(http.MethodGet, "https://routes.example.com/", nil)
		req.URL.Path = p
		req.RequestURI = p
		addBrowserHeaders(req)
		if rec := h.do(req); rec.Code != want {
			t.Fatalf("%s: status %d, want %d", p, rec.Code, want)
		}
	}
}

// A client must not be able to drop the identity headers forward auth injects by naming them in Connection.
func TestConnectionHeaderCannotStripAuthIdentityHeaders(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{authSite("auth.example.com")}
	})
	h.authAllow = true
	req := httptest.NewRequest(http.MethodGet, "https://auth.example.com/dashboard", nil)
	addBrowserHeaders(req)
	req.Header.Set("Connection", "keep-alive, Remote-Groups, Remote-User")
	h.do(req)
	_, hdrs, _ := h.snapshot()
	if hdrs.Get("Remote-User") != "alice" || hdrs.Get("Remote-Groups") != "users" {
		t.Fatalf("Connection header stripped auth identity headers; upstream got Remote-User=%q Remote-Groups=%q",
			hdrs.Get("Remote-User"), hdrs.Get("Remote-Groups"))
	}
}

// Rack, CGI/WSGI and PHP turn both "Remote-User" and "Remote_User" into HTTP_REMOTE_USER, so an underscore variant
// of a header Gymbag strips or sets would let a client spoof it.
func TestUnderscoreHeaderVariantsCannotSpoofIdentityOrClientIP(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{authSite("auth.example.com")}
	})
	h.authAllow = true
	req := httptest.NewRequest(http.MethodGet, "https://auth.example.com/dashboard", nil)
	addBrowserHeaders(req)
	req.Header["Remote_User"] = []string{"mallory"}
	req.Header["Remote_groups"] = []string{"admins"}
	req.Header["X_Forwarded_For"] = []string{"10.0.0.1"}
	req.Header["X_real_ip"] = []string{"10.0.0.1"}
	req.Header["X_Custom_Token"] = []string{"kept"}
	h.do(req)
	_, hdrs, _ := h.snapshot()
	for name := range hdrs {
		if strings.EqualFold(strings.ReplaceAll(name, "_", "-"), "Remote-User") && name != "Remote-User" ||
			strings.EqualFold(strings.ReplaceAll(name, "_", "-"), "Remote-Groups") && name != "Remote-Groups" ||
			strings.EqualFold(name, "X_Forwarded_For") || strings.EqualFold(name, "X_Real_Ip") {
			t.Fatalf("underscore variant %q reached the upstream: %v", name, hdrs[name])
		}
	}
	if hdrs.Get("Remote-User") != "alice" {
		t.Fatalf("auth identity lost: %v", hdrs)
	}
	if len(hdrs["X_Custom_Token"]) != 1 || hdrs["X_Custom_Token"][0] != "kept" {
		t.Fatalf("unrelated underscore headers must still be forwarded: %v", hdrs)
	}
}

// Headers that frameworks trust to rewrite the request path, scheme, port or client IP are Gymbag's to set.
func TestSpoofableForwardingHeadersAreNotForwarded(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		site := protectedSite("fwd.example.com")
		site.Protect = false
		c.Sites = []config.SiteConfig{site}
	})
	req := httptest.NewRequest(http.MethodGet, "https://fwd.example.com/public", nil)
	addBrowserHeaders(req)
	spoofed := map[string]string{
		"Forwarded":           "for=10.0.0.1;proto=https;host=evil.example",
		"X-Original-Url":      "/admin/delete-all",
		"X-Rewrite-Url":       "/admin/delete-all",
		"X-Forwarded-Ssl":     "on",
		"X-Forwarded-Port":    "443",
		"X-Forwarded-Prefix":  "/evil",
		"X-Forwarded-Scheme":  "https",
		"X-Forwarded-Server":  "evil",
		"X-Forwarded-Uri":     "/admin",
		"X-Forwarded-Method":  "DELETE",
		"Front-End-Https":     "on",
		"X-Url-Scheme":        "https",
		"True-Client-Ip":      "10.0.0.1",
		"X-Client-Ip":         "10.0.0.1",
		"X-Cluster-Client-Ip": "10.0.0.1",
		"Cf-Connecting-Ip":    "10.0.0.1",
		"Fastly-Client-Ip":    "10.0.0.1",
	}
	for k, v := range spoofed {
		req.Header.Set(k, v)
	}
	h.do(req)
	_, hdrs, _ := h.snapshot()
	for k := range spoofed {
		if v := hdrs.Get(k); v != "" {
			t.Fatalf("client-supplied %s reached the upstream: %q", k, v)
		}
	}
	if hdrs.Get("X-Forwarded-For") != "203.0.113.50" || hdrs.Get("X-Forwarded-Proto") != "https" {
		t.Fatalf("Gymbag's own forwarding headers are wrong: %v", hdrs)
	}
}

// A trusted proxy in front of Gymbag may legitimately set client-IP headers such as CF-Connecting-IP.
func TestClientIPHeadersFromTrustedProxiesAreKept(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		site := protectedSite("cdn.example.com")
		site.Protect = false
		c.Sites = []config.SiteConfig{site}
		c.TrustedProxies = []string{"198.51.100.0/24"}
	})
	req := httptest.NewRequest(http.MethodGet, "https://cdn.example.com/", nil)
	addBrowserHeaders(req)
	req.RemoteAddr = "198.51.100.7:443"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
	h.do(req)
	_, hdrs, _ := h.snapshot()
	if hdrs.Get("Cf-Connecting-Ip") != "203.0.113.9" || hdrs.Get("X-Forwarded-For") != "203.0.113.9" {
		t.Fatalf("headers from a trusted proxy were dropped: %v", hdrs)
	}
}

// On a plain-HTTP listener an absolute-form request line ("GET https://host/ HTTP/1.1") sets r.URL.Scheme, which
// must not make Gymbag claim the request was HTTPS.
func TestAbsoluteFormRequestCannotSpoofScheme(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		site := protectedSite("plain.example.com")
		site.Protect = false
		c.Sites = []config.SiteConfig{site}
		c.TLS.Mode = "off"
	})
	req := httptest.NewRequest(http.MethodGet, "http://plain.example.com/", nil)
	addBrowserHeaders(req)
	req.URL.Scheme = "https"
	req.RemoteAddr = "203.0.113.50:40000"
	rec := httptest.NewRecorder()
	h.rt.HTTPHandler.ServeHTTP(rec, req)
	_, hdrs, _ := h.snapshot()
	if got := hdrs.Get("X-Forwarded-Proto"); got != "http" {
		t.Fatalf("X-Forwarded-Proto = %q on a plain-HTTP connection, want http", got)
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS must not be sent on a plain-HTTP response")
	}
}

// A copy_headers destination may be a header the forwarder drops from clients (X-Original-Url). The value forward
// auth vouched for must still reach the backend, and the client's own copy must not.
func TestCopyHeadersIntoSpoofableHeaderNamesReachBackend(t *testing.T) {
	var sendAllowedURI atomic.Bool
	h := newHardeningRuntime(t, func(c *config.Config) {
		site := authSite("auth.example.com")
		site.Auth.CopyHeaders = []string{"Remote-User", "Allowed-Uri>X-Original-Url"}
		c.Sites = []config.SiteConfig{site}
	}, func(o *RuntimeOptions) {
		o.AuthHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			hdr := http.Header{"Remote-User": []string{"alice"}}
			if sendAllowedURI.Load() {
				hdr.Set("Allowed-Uri", "/verified/path")
			}
			return &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
	})
	send := func() http.Header {
		req := httptest.NewRequest(http.MethodGet, "https://auth.example.com/dashboard", nil)
		addBrowserHeaders(req)
		req.Header.Set("X-Original-Url", "/spoofed/by-client")
		if rec := h.do(req); rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		_, hdrs, _ := h.snapshot()
		return hdrs
	}
	sendAllowedURI.Store(true)
	if got := send().Values("X-Original-Url"); len(got) != 1 || got[0] != "/verified/path" {
		t.Fatalf("backend got X-Original-Url %q, want only the verified value", got)
	}
	sendAllowedURI.Store(false)
	if got := send().Values("X-Original-Url"); len(got) != 0 {
		t.Fatalf("backend got the client's X-Original-Url %q", got)
	}
}

// Static roots must not serve dotfiles (.git, .env, .htpasswd) or follow symlinks out of the root.
func TestStaticRouteHidesDotfilesAndStaysInsideRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "public")
	for _, dir := range []string{filepath.Join(root, ".git"), filepath.Join(root, ".well-known"), filepath.Join(root, "docs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(root, ".git", "config"):              "GIT-CONFIG",
		filepath.Join(root, ".env"):                        "DB_PASSWORD=hunter2",
		filepath.Join(root, ".well-known", "security.txt"): "Contact: security@example.com",
		filepath.Join(root, "docs", "index.html"):          "DOCS",
		filepath.Join(parent, "outside.txt"):               "OUTSIDE-ROOT",
	}
	for p, body := range files {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(parent, "outside.txt"), filepath.Join(root, "escape.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "files.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes:  []config.RouteConfig{{Path: "/*", Root: root, Browse: true}},
		}}
	})
	get := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://files.example.com"+p, nil)
		addBrowserHeaders(req)
		return h.do(req)
	}
	for _, p := range []string{"/.git/config", "/.env", "/docs/../.env", "/escape.txt"} {
		rec := get(p)
		if rec.Code == http.StatusOK {
			t.Fatalf("GET %s served %q", p, rec.Body.String())
		}
	}
	if rec := get("/"); strings.Contains(rec.Body.String(), ".git") || strings.Contains(rec.Body.String(), ".env") {
		t.Fatalf("directory listing exposes dotfiles: %s", rec.Body.String())
	}
	if rec := get("/.well-known/security.txt"); rec.Code != http.StatusOK {
		t.Fatalf("/.well-known must stay reachable, got %d", rec.Code)
	}
	if rec := get("/docs/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "DOCS") {
		t.Fatalf("regular files must still be served, got %d %q", rec.Code, rec.Body.String())
	}
}

// The dotfile rule must also hold for files a request reaches indirectly: through a symlink inside the root
// ("config -> .env"), as a configured index or fallback file, or with '\' as the separator (Windows).
func TestStaticRouteDotfileRuleCoversSymlinksIndexAndFallback(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{filepath.Join(root, ".git"), filepath.Join(root, "docs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for p, body := range map[string]string{
		filepath.Join(root, ".git", "config"):     "GIT-CONFIG",
		filepath.Join(root, ".env"):               "DB_PASSWORD=hunter2",
		filepath.Join(root, "docs", "index.html"): "DOCS",
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"config":     ".env",
		"gitdir":     ".git",
		"chain":      "config",
		"nested":     "docs/../.env",
		"alias.html": "docs/index.html",
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
	}

	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "files.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes: []config.RouteConfig{
				{Path: "/spa/*", StripPrefix: "/spa", Root: root, Index: []string{".env"}, Fallback: "/.env"},
				{Path: "/*", Root: root, Browse: true, Index: []string{".env", "index.html"}},
			},
		}}
	})
	get := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://files.example.com"+p, nil)
		addBrowserHeaders(req)
		return h.do(req)
	}
	for _, p := range []string{"/config", "/chain", "/nested", "/gitdir/config", "/gitdir/", "/spa/", "/spa/missing.html"} {
		if rec := get(p); strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "GIT-CONFIG") || rec.Code == http.StatusOK {
			t.Fatalf("GET %s served a dotfile: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := get("/"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "config") || strings.Contains(rec.Body.String(), "gitdir") || strings.Contains(rec.Body.String(), "chain") {
		t.Fatalf("directory listing shows links to dotfiles: %d %s", rec.Code, rec.Body.String())
	}
	if rec := get("/docs/"); rec.Code != http.StatusOK || rec.Body.String() != "DOCS" {
		t.Fatalf("index.html after a hidden index candidate: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get("/alias.html"); rec.Code != http.StatusOK || rec.Body.String() != "DOCS" {
		t.Fatalf("a symlink to a regular file must still be served: %d %q", rec.Code, rec.Body.String())
	}
	for _, p := range []string{"/assets\\.env", "assets\\.git\\config", "/a/.env", "\\.env"} {
		if !hasHiddenSegment(p) {
			t.Errorf("hasHiddenSegment(%q) = false", p)
		}
	}
}

// The dotfile check must hold for the file that is actually opened. Someone who can write to the static root could
// otherwise swap a checked directory or file for a symlink to a dotfile right after the check.
func TestStaticRouteDotfileCheckSurvivesSymlinkSwaps(t *testing.T) {
	for _, tc := range []struct {
		name, request, swap, target string
	}{
		{"directory", "docs/page.html", "docs", ".git"},
		{"file", "docs/page.html", "page.html", ".secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for p, body := range map[string]string{
				"docs/page.html": "PUBLIC", "docs/.secret": "SECRET", ".git/page.html": "SECRET",
			} {
				full := filepath.Join(root, filepath.FromSlash(p))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			swapped := false
			staticOpenHook = func(name string) {
				if name != tc.swap || swapped {
					return
				}
				swapped = true
				dir := root
				if tc.swap == "page.html" {
					dir = filepath.Join(root, "docs")
				}
				if err := os.Rename(filepath.Join(dir, tc.swap), filepath.Join(dir, tc.swap+".orig")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(tc.target, filepath.Join(dir, tc.swap)); err != nil {
					t.Skipf("symlinks unsupported: %v", err)
				}
			}
			t.Cleanup(func() { staticOpenHook = nil })

			f, err := openVisible(r, tc.request)
			if !swapped {
				t.Fatal("the hook never ran")
			}
			if err == nil {
				body, _ := io.ReadAll(f)
				_ = f.Close()
				t.Fatalf("opened %q after the swap, read %q", tc.request, body)
			}
		})
	}
}

// A route can match both readings of a path while its strip_prefix covers a segment with parameters ("/api*" with
// strip_prefix "/api/v1"). The prefix must still come off, or a servlet backend would see "/api/v1/cart" for a request
// that matched as "/cart".
func TestStripPrefixRemovesParameterBearingPrefixSegments(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "java.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes:  []config.RouteConfig{{Path: "/api*", StripPrefix: "/api/v1", Upstreams: []string{"http://tomcat:8080"}}},
		}}
	})
	req := httptest.NewRequest(http.MethodGet, "https://java.example.com/", nil)
	req.URL.Path = "/api;x/v1/cart;jsessionid=ABC"
	req.RequestURI = req.URL.Path
	addBrowserHeaders(req)
	if rec := h.do(req); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	h.mu.Lock()
	gotURI := h.upstreamURI
	h.mu.Unlock()
	if gotURI != "/cart;jsessionid=ABC" {
		t.Fatalf("forwarded URI = %q, want the prefix stripped and the remaining parameters kept", gotURI)
	}
}

// A static route must not open FIFOs or other special files, even through a symlink: opening a FIFO without a
// writer blocks, which would hang a request for its directory listing. A symlinked file keeps the MIME type of the
// requested name ("app.js -> build/app.txt" is still JavaScript).
func TestStaticRouteSkipsSpecialFilesAndKeepsRequestedMIMEType(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "build", "app.txt"), []byte("export const x = 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("build/app.txt", filepath.Join(root, "app.js")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "files.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes:  []config.RouteConfig{{Path: "/*", Root: root, Browse: true, Index: []string{"none.html"}}},
		}}
	})
	get := func(p string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "https://files.example.com"+p, nil)
		addBrowserHeaders(req)
		return h.do(req)
	}
	if rec := get("/app.js"); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("GET /app.js: %d %q, want JavaScript", rec.Code, rec.Header().Get("Content-Type"))
	}

	if err := mkfifo(filepath.Join(root, "pipe")); err != nil {
		t.Skipf("FIFOs unsupported: %v", err)
	}
	if err := os.Symlink("pipe", filepath.Join(root, "pipe-link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/", "/pipe", "/pipe-link"} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- get(p) }()
		select {
		case rec := <-done:
			if p != "/" && rec.Code == http.StatusOK {
				t.Fatalf("GET %s served a FIFO", p)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("GET %s blocked on a FIFO", p)
		}
	}
}

// A file or directory replaced with a FIFO between openVisible's Lstat and its open must not block the open (and
// with it the request or the directory listing that checks a symlink to it).
func TestStaticRouteDoesNotBlockOnAFIFOSwappedIn(t *testing.T) {
	if err := mkfifo(filepath.Join(t.TempDir(), "probe")); err != nil {
		t.Skipf("FIFOs unsupported: %v", err)
	}
	for _, swap := range []string{"docs", "page.html"} {
		t.Run(swap, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "docs", "page.html"), []byte("PUBLIC"), 0o644); err != nil {
				t.Fatal(err)
			}
			r, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			swapped := false
			staticOpenHook = func(name string) {
				if name != swap || swapped {
					return
				}
				swapped = true
				path := filepath.Join(root, "docs")
				if swap == "page.html" {
					path = filepath.Join(path, swap)
				}
				if err := os.Rename(path, path+".orig"); err != nil {
					t.Error(err)
					return
				}
				if err := mkfifo(path); err != nil {
					t.Error(err)
				}
			}
			t.Cleanup(func() { staticOpenHook = nil })

			done := make(chan error, 1)
			go func() {
				f, err := openVisible(r, "docs/page.html")
				if err == nil {
					_ = f.Close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if !swapped {
					t.Fatal("the hook never ran")
				}
				if err == nil {
					t.Fatal("opened docs/page.html after a FIFO replaced it")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("openVisible blocked on a FIFO swapped in after Lstat")
			}
		})
	}
}

// Dropping ";parameters" is only for matching: a strip_prefix proxy route still forwards them (e.g. jsessionid).
func TestStripPrefixKeepsPathParametersForBackend(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		defOff := false
		c.Sites = []config.SiteConfig{{
			Domain:  "java.example.com",
			Protect: false,
			WAF:     config.SiteWAFConfig{VerifyLevel: config.VerifyLevelAlways, DefaultRules: &defOff},
			Routes:  []config.RouteConfig{{Path: "/api/*", StripPrefix: "/api", Upstreams: []string{"http://tomcat:8080"}}},
		}}
	})
	req := httptest.NewRequest(http.MethodGet, "https://java.example.com/api/cart;jsessionid=ABC123?x=1", nil)
	addBrowserHeaders(req)
	h.do(req)
	h.mu.Lock()
	gotURI := h.upstreamURI
	h.mu.Unlock()
	if gotURI != "/cart;jsessionid=ABC123?x=1" {
		t.Fatalf("forwarded URI = %q, want the ;jsessionid parameter kept", gotURI)
	}
}
