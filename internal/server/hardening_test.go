package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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

func newHardeningRuntime(t *testing.T, mutate func(*config.Config)) *hardeningRuntime {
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
	rt, err := BuildRuntime(context.Background(), cfg, RuntimeOptions{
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
	})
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
// "/admin/users" to Tomcat/Jetty/Spring while route and auth matching saw a different path.
func TestPathParametersCannotDodgeRouteAuth(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		c.Sites = []config.SiteConfig{authSite("auth.example.com")}
	})
	for _, p := range []string{"/admin;jsessionid=1/users", "/admin;/users", "/public/..;/admin/users", "/public;x/..;/admin/users"} {
		before, _, beforeAuth := h.snapshot()
		req := httptest.NewRequest(http.MethodGet, "https://auth.example.com/", nil)
		req.URL.Path = p
		req.RequestURI = p
		addBrowserHeaders(req)
		rec := h.do(req)
		after, _, afterAuth := h.snapshot()
		if after != before || afterAuth == beforeAuth {
			t.Fatalf("%s skipped forward auth (status %d, upstream calls %d->%d, auth calls %d->%d)", p, rec.Code, before, after, beforeAuth, afterAuth)
		}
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
