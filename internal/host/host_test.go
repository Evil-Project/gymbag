package host

import "testing"

func TestNormalizeAndFromHeader(t *testing.T) {
	if got := Normalize(" Example.COM. "); got != "example.com" {
		t.Fatalf("Normalize = %q, want example.com", got)
	}
	if got := FromHeader("App.Example.COM:8443"); got != "app.example.com" {
		t.Fatalf("FromHeader = %q, want app.example.com", got)
	}
	if got := FromHeader("[::1]:8443"); got != "::1" {
		t.Fatalf("FromHeader IPv6 = %q, want ::1", got)
	}
	if got := FromHeader("[2001:db8::1]"); got != "2001:db8::1" {
		t.Fatalf("FromHeader bare IPv6 = %q, want 2001:db8::1", got)
	}
}

func TestIsPublic(t *testing.T) {
	publicCases := []string{"example.com", "sub.domain.org"}
	for _, tc := range publicCases {
		if !IsPublic(tc) {
			t.Errorf("IsPublic(%q) = false, want true", tc)
		}
	}
	privateCases := []string{"", "localhost", "api.localhost", "printer.local", "*.example.com", "127.0.0.1", "::1"}
	for _, tc := range privateCases {
		if IsPublic(tc) {
			t.Errorf("IsPublic(%q) = true, want false", tc)
		}
	}
}

func TestCovers(t *testing.T) {
	if !Covers("*.example.com", "www.example.com") {
		t.Fatal("expected wildcard to cover one label")
	}
	if Covers("*.example.com", "example.com") {
		t.Fatal("expected wildcard not to cover apex")
	}
	if Covers("*.example.com", "a.b.example.com") {
		t.Fatal("expected wildcard not to cover multiple labels")
	}
	if !Covers("Example.COM.", "example.com") {
		t.Fatal("expected exact match after normalization")
	}
}

func TestParseSiteAddress(t *testing.T) {
	h, port, ok, err := ParseSiteAddress("https://App.Example.com:8443,")
	if err != nil || !ok || h != "app.example.com" || port != 8443 {
		t.Fatalf("got (%q, %d, %v, %v)", h, port, ok, err)
	}
	h, port, ok, err = ParseSiteAddress("[::1]:9443")
	if err != nil || !ok || h != "::1" || port != 9443 {
		t.Fatalf("got (%q, %d, %v, %v)", h, port, ok, err)
	}
}

func TestAuthorityBoundaries(t *testing.T) {
	for _, bad := range []string{"", "   ", "[::1", "[::1].external", "[localhost]", "[::1]:", "[::1]:65536", "a.test:0", "a.test:http", "a.test:123:456", "a.test@other", "a.test/path", "a.test\\path", "a.test?query"} {
		if got := FromHeader(bad); got != "" {
			t.Errorf("FromHeader(%q) = %q", bad, got)
		}
	}
	for raw, want := range map[string]string{"  App.test:80  ": "app.test", "[::1]:65535": "::1", "::1": "::1", "[2001:DB8::1]": "2001:db8::1"} {
		if got := FromHeader(raw); got != want {
			t.Errorf("FromHeader(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := FormatForURL("[2001:DB8::1]"); got != "[2001:db8::1]" {
		t.Fatal(got)
	}
	if got := FormatForURL("App.test."); got != "app.test" {
		t.Fatal(got)
	}
	if Covers("", "example.org") || Covers("*.example.com", "other.test") || Covers("a.test", "b.test") {
		t.Fatal("unrelated domain matched")
	}
}

func TestParseSiteAddressBoundaries(t *testing.T) {
	for _, raw := range []string{"", ":8080", "ftp://host", "https://", "https://test:65536", "[::1]:bad", "app.test:0"} {
		if _, _, _, err := ParseSiteAddress(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, tc := range []struct {
		input, name string
		port        int
	}{
		{"https://Example.COM", "example.com", 0}, {"app.test:1", "app.test", 1}, {"[::1]", "::1", 0}, {"example.org,", "example.org", 0},
	} {
		name, port, has, err := ParseSiteAddress(tc.input)
		if err != nil || name != tc.name || port != tc.port || has != (port != 0) {
			t.Errorf("%q = %s %d %v %v", tc.input, name, port, has, err)
		}
	}
}
