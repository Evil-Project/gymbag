package clientip

import (
	"net/netip"
	"testing"
)

func TestResolve(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	tests := []struct {
		name    string
		peer    string
		xff     []string
		xRealIP string
		want    string
	}{
		{"untrusted peer ignores headers", "198.51.100.9", []string{"1.2.3.4"}, "1.2.3.4", "198.51.100.9"},
		{"single line", "10.0.0.5", []string{"1.2.3.4, 198.51.100.7"}, "", "198.51.100.7"},
		{"proxy adds its own line after a forged one", "10.0.0.5", []string{"1.2.3.4", "198.51.100.7"}, "", "198.51.100.7"},
		{"trusted hops are skipped across lines", "10.0.0.5", []string{"198.51.100.7, 10.0.0.9", "10.0.0.8"}, "", "198.51.100.7"},
		{"garbage hop falls back to the peer", "10.0.0.5", []string{"not-an-ip, also bogus", "10.0.0.8"}, "", "10.0.0.5"},
		{"garbage hop after the client is never reached", "10.0.0.5", []string{"bogus", "198.51.100.7"}, "", "198.51.100.7"},
		{"hop with port", "10.0.0.5", []string{"198.51.100.7:4711"}, "", "198.51.100.7"},
		{"bracketed IPv6 hop with port", "10.0.0.5", []string{"[2001:db8::7]:443"}, "", "2001:db8::7"},
		{"bracketed IPv6 hop", "10.0.0.5", []string{"[2001:db8::7]"}, "", "2001:db8::7"},
		{"IPv4-mapped hop is normalized", "10.0.0.5", []string{"::ffff:198.51.100.7"}, "", "198.51.100.7"},
		{"zone is dropped", "10.0.0.5", []string{"fe80::1%eth0"}, "", "fe80::1"},
		{"IPv6 is normalized", "10.0.0.5", []string{"2001:DB8:0:0::7"}, "", "2001:db8::7"},
		{"IPv4-mapped trusted peer", "::ffff:10.0.0.5", []string{"198.51.100.7"}, "", "198.51.100.7"},
		{"only trusted hops uses X-Real-IP", "10.0.0.5", []string{"10.0.0.9"}, "198.51.100.7", "198.51.100.7"},
		{"no XFF uses X-Real-IP", "10.0.0.5", nil, "198.51.100.7", "198.51.100.7"},
		{"invalid X-Real-IP falls back to the peer", "10.0.0.5", nil, "bogus", "10.0.0.5"},
		{"empty lines and hops are skipped", "10.0.0.5", []string{"198.51.100.7,, ", ""}, "", "198.51.100.7"},
		{"IPv6 trusted proxy", "fd00::1", []string{"2001:db8::7, fd00::2"}, "", "2001:db8::7"},
	}
	for _, tc := range tests {
		if got := Resolve(tc.peer, tc.xff, tc.xRealIP, trusted); got != tc.want {
			t.Errorf("%s: Resolve(%q, %q, %q) = %q, want %q", tc.name, tc.peer, tc.xff, tc.xRealIP, got, tc.want)
		}
	}
	mapped := []netip.Prefix{netip.MustParsePrefix("::ffff:10.0.0.0/104")}
	for _, peer := range []string{"::ffff:10.0.0.5", "10.0.0.5"} {
		if got := Resolve(peer, []string{"198.51.100.7"}, "", mapped); got != "198.51.100.7" {
			t.Errorf("Resolve with IPv4-mapped trusted prefix, peer %q = %q, want 198.51.100.7", peer, got)
		}
	}
	if got := Resolve("10.0.0.5", []string{"1.2.3.4"}, "", nil); got != "10.0.0.5" {
		t.Errorf("Resolve without trusted proxies = %q, want the peer", got)
	}
}

func TestRateLimitKey(t *testing.T) {
	tests := []struct{ in, want string }{
		{"203.0.113.7", "203.0.113.7"},
		{"2001:db8:1:2:aaaa:bbbb:cccc:dddd", "2001:db8:1:2::/64"},
		{"2001:db8:1:2::1", "2001:db8:1:2::/64"},
		{"2001:db8:1:3::1", "2001:db8:1:3::/64"},
		{"fe80::1%eth0", "fe80::/64"},
		{"::ffff:203.0.113.7", "203.0.113.7"},
		{"not-an-ip", "not-an-ip"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := RateLimitKey(tc.in); got != tc.want {
			t.Errorf("RateLimitKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTrustAndInvalidAddresses(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if IsTrusted("192.0.2.9", nil) || !IsTrusted("::ffff:192.0.2.9", trusted) || IsTrusted("192.0.3.9", trusted) {
		t.Fatal("trusted prefix mismatch")
	}
	for _, bad := range []string{"", "[not-ip]", "host:bad"} {
		if _, ok := ParseAddr(bad); ok || IsTrusted(bad, trusted) {
			t.Errorf("trusted invalid peer %q", bad)
		}
		if got := RateLimitKey(bad); got != bad {
			t.Errorf("invalid address %q changed to %q", bad, got)
		}
	}
}
