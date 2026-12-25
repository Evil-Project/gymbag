package proxy

import (
	"net/http"
	"testing"

	"gymbag/internal/config"
)

func TestRouterSnapshotIsolation(t *testing.T) {
	var empty SiteRouter
	if _, ok := empty.Resolve("example.com"); ok || empty.HasSites() || empty.Sites() != nil {
		t.Fatal("zero router resolved a site")
	}
	sites := []config.SiteConfig{
		{Domain: "*.test", Upstreams: []string{"http://default"}},
		{Domain: "api.test", Upstreams: []string{"http://one", "https://two"},
			Headers: map[string]string{"X-Version": "old"},
			Auth:    &config.ForwardAuthConfig{URL: "http://auth", CopyHeaders: []string{"Remote-User", "Auth-Email>Remote-Email"}, Paths: []string{"/private/*"}, ExceptPaths: []string{"/private/public/*"}},
			Routes:  []config.RouteConfig{{Path: "/v1/*", Upstreams: []string{"http://one/v1", "http://two/v1"}}}},
	}
	r := NewSiteRouterWithIntel(sites, nil, nil, nil, "verify")
	if !r.HasSites() {
		t.Fatal("missing sites")
	}
	old, name, ok := r.ResolveWithHost("API.test.:8443")
	if !ok || name != "api.test" || old.Config.Domain != "api.test" {
		t.Fatal("exact site should win over wildcard")
	}
	if wildcard, ok := r.Resolve("one.test"); !ok || wildcard.NextUpstream() != "http://default" || wildcard.NextParsedUpstream().Hostname != "default" {
		t.Fatal("wildcard did not resolve")
	}
	for _, bad := range []string{"", "one.two.test", "api.test:invalid", "[api.test]"} {
		if _, ok := r.Resolve(bad); ok {
			t.Errorf("unexpected resolution of %q", bad)
		}
	}
	if !old.Auth.AppliesToRequestPath("/private;x/a") || old.Auth.AppliesToRequestPath("/private/public/file") || old.Auth.AppliesTo("/else") {
		t.Fatal("auth path policy changed")
	}
	if old.NextUpstream() != "http://one" || old.NextParsedUpstream().Hostname != "two" || old.NextUpstream() != "http://one" {
		t.Fatal("site round robin")
	}
	route := old.MatchRoute("/v1/items")
	if route == nil || route.NextParsedUpstream().Hostname != "one" || route.NextUpstream() != "http://two/v1" || old.MatchRoute("/v2/items") != nil {
		t.Fatal("path selection or round robin")
	}
	sites[1].Headers["X-Version"] = "external"
	next := r.Sites()
	next[1].Routes[0].Upstreams[0] = "https://new"
	next[1].Auth.CopyHeaders[0] = "X-New"
	if old.Config.Headers["X-Version"] != "old" || route.NextUpstream() != "http://one/v1" || old.Config.Auth.CopyHeaders[0] != "Remote-User" {
		t.Fatal("editing input or snapshot changed live routing")
	}
	r.ReloadWithIntel(next, nil, nil, nil, "verify")
	current, _ := r.Resolve("api.test")
	if current.MatchRoute("/v1/file").NextParsedUpstream().Hostname != "new" || old.Config.Routes[0].Upstreams[0] != "http://one/v1" {
		t.Fatal("reload failed to isolate in-flight route")
	}
	r.Reload(nil, nil, nil)
	if r.HasSites() {
		t.Fatal("removed sites remained live")
	}
}

func TestForwardingHeaderBoundary(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		h := http.Header{"X_Forwarded_For": {"fake"}, "Cf-Connecting-Ip": {"192.0.2.4"}, "Forwarded": {"spoof"}, "Remote_User": {"fake"}, "X-Original-Url": {"/private"}, "X-Request-Id": {"keep"}}
		SanitizeRequestHeaders(h, trusted, "Remote-User")
		if h.Get("X-Request-Id") != "keep" || (h.Get("Cf-Connecting-Ip") != "") != trusted || h.Get("Forwarded") != "" || h.Get("X_Forwarded_For") != "" || h.Get("Remote_User") != "" || h.Get("X-Original-Url") != "" {
			t.Errorf("trusted %v: %v", trusted, h)
		}
	}
	h := http.Header{"X-Original-Url": {"/verified"}, "X-Rewrite-Url": {"spoof"}, "Connection": {"Upgrade, X-Hop"}, "X-Hop": {"drop"}}
	ctx := WithVerifiedHeaders(t.Context(), "X-Original-Url")
	for _, forward := range []http.Header{
		forwardRequestHeaders(h, "app.test", "192.0.2.1", "https", verifiedHeaders(ctx)),
		webSocketForwardHeaders(h, "app.test", "192.0.2.1", "https", verifiedHeaders(ctx)),
	} {
		if forward.Get("X-Original-Url") != "/verified" || forward.Get("X-Rewrite-Url") != "" || forward.Get("X-Hop") != "" {
			t.Errorf("forwarded headers: %v", forward)
		}
	}
}
