package server

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

// Proxies such as HAProxy add their own X-Forwarded-For line after the client's, so every line must be read.
func TestResolveClientIPReadsEveryForwardedForLine(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:40000"
	r.Header.Add("X-Forwarded-For", "1.2.3.4")
	r.Header.Add("X-Forwarded-For", "198.51.100.7")
	if got := ResolveClientIP(r, trusted); got != "198.51.100.7" {
		t.Fatalf("ResolveClientIP = %q, want 198.51.100.7 (the hop the trusted proxy added)", got)
	}

	r.Header.Del("X-Forwarded-For")
	r.Header.Add("X-Forwarded-For", "not-an-ip")
	if got := ResolveClientIP(r, trusted); got != "10.0.0.5" {
		t.Fatalf("ResolveClientIP with a non-IP hop = %q, want the trusted peer 10.0.0.5", got)
	}
}
