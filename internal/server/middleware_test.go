package server

import (
	"net/http"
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

// The Admin API has no authentication, so it must not answer a web page that reached it through DNS rebinding
// (a foreign Host) or a cross-site request (a foreign Origin).
func TestAdminHostGuard(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	tests := []struct {
		adminAddr, host, origin string
		want                    int
	}{
		{"127.0.0.1:2019", "127.0.0.1:2019", "", http.StatusOK},
		{"[::1]:2019", "[::1]:2019", "", http.StatusOK},
		{"127.0.0.1:2019", "localhost:2019", "", http.StatusOK},
		{"0.0.0.0:2019", "192.0.2.10:2019", "", http.StatusOK},
		{"admin.internal:2019", "admin.internal:2019", "", http.StatusOK},
		{"127.0.0.1:2019", "127.0.0.1:2019", "http://127.0.0.1:2019", http.StatusOK},
		{"127.0.0.1:2019", "attacker.example:2019", "", http.StatusForbidden},
		{"127.0.0.1:2019", "attacker.example", "http://attacker.example", http.StatusForbidden},
		{"127.0.0.1:2019", "", "", http.StatusForbidden},
		{"127.0.0.1:2019", "127.0.0.1:2019", "http://attacker.example", http.StatusForbidden},
		{"127.0.0.1:2019", "localhost:2019", "http://localhost:3000", http.StatusForbidden},
		{"127.0.0.1:2019", "127.0.0.1:2019", "null", http.StatusForbidden},
		{"127.0.0.1:80", "127.0.0.1", "https://127.0.0.1", http.StatusForbidden},
		{"127.0.0.1:80", "127.0.0.1:80", "http://127.0.0.1", http.StatusOK},
		{"127.0.0.1:80", "127.0.0.1", "http://127.0.0.1:80", http.StatusOK},
		{"[::1]:2019", "[::1]:2019", "http://[::1]:2019", http.StatusOK},
	}
	for _, tc := range tests {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/config", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		AdminHostGuard(tc.adminAddr, next).ServeHTTP(rec, r)
		if rec.Code != tc.want {
			t.Errorf("admin %s, Host %q, Origin %q: status %d, want %d", tc.adminAddr, tc.host, tc.origin, rec.Code, tc.want)
		}
	}
}

func TestAdminTokenAuth(t *testing.T) {
	const token = "admin-token-0123456789abcdef"
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	cases := []struct {
		name   string
		token  string
		header string
		want   int
	}{
		{"valid bearer token", token, "Bearer " + token, http.StatusNoContent},
		{"scheme is case-insensitive", token, "bearer " + token, http.StatusNoContent},
		{"missing header", token, "", http.StatusUnauthorized},
		{"wrong token", token, "Bearer " + token + "x", http.StatusUnauthorized},
		{"token prefix", token, "Bearer " + token[:10], http.StatusUnauthorized},
		{"basic scheme", token, "Basic " + token, http.StatusUnauthorized},
		{"empty configured token denies all", "", "Bearer ", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:2019/api/v1/config", nil)
			if tc.header != "" {
				r.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			AdminTokenAuth(func() string { return tc.token }, next).ServeHTTP(rec, r)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d", rec.Code, tc.want)
			}
			if tc.want == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("401 without WWW-Authenticate")
			}
		})
	}
}
