package config

import "testing"

// "*" matches any sequence of characters, including "\n", so "/admin/users\n" cannot dodge an "/admin/*"
// route or auth matcher that "/admin/users" hits.
func TestCompilePathMatcherGlobSpansNewlines(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"/admin/*", "/admin/users", true},
		{"/admin/*", "/admin/users\n", true},
		{"/admin/*", "/admin/\r\n/users", true},
		{"/api/*/export", "/api/v1\n/export", true},
		{"*.css", "/a\n.css", true},
		{"/admin/*", "/public/users\n", false},
		{"/admin", "/admin\n", false},
	}
	for _, tc := range tests {
		match, err := CompilePathMatcher(tc.pattern)
		if err != nil {
			t.Fatalf("CompilePathMatcher(%q): %v", tc.pattern, err)
		}
		if got := match(tc.path); got != tc.want {
			t.Errorf("CompilePathMatcher(%q)(%q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

// Matching uses the path the way most backends resolve it, so "//admin" or "/./admin" cannot dodge "/admin/*".
func TestCanonicalMatchPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/", "/"},
		{"/admin/users", "/admin/users"},
		{"/admin/users/", "/admin/users/"},
		{"//admin/users", "/admin/users"},
		{"/admin//users", "/admin/users"},
		{"/./admin/users", "/admin/users"},
		{"/admin/./users", "/admin/users"},
		{"/public/../admin/users", "/admin/users"},
		{"/admin\\users", "/admin/users"},
		{"/\\admin/users", "/admin/users"},
		{"/admin/.", "/admin/"},
		{"/admin\\.", "/admin/"},
		{"/admin/..", "/"},
		{"/.", "/"},
		{"/.well-known/acme-challenge/x", "/.well-known/acme-challenge/x"},
		{"*", "*"},
	}
	for _, tc := range tests {
		if got := CanonicalMatchPath(tc.in); got != tc.want {
			t.Errorf("CanonicalMatchPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Many backends route case-insensitively, so "/ADMIN/users" must not dodge an "/admin/*" matcher.
func TestCompilePathMatcherIgnoresCase(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"/admin/*", "/ADMIN/users", true},
		{"/admin/*", "/adMIN/Users", true},
		{"/login", "/LOGIN", true},
		{"*.PHP", "/index.php", true},
		{"~^/admin/", "/Admin/users", true},
		{"~(?-i)^/admin/", "/Admin/users", false},
		{"/admin/*", "/administrator", false},
	}
	for _, tc := range tests {
		match, err := CompilePathMatcher(tc.pattern)
		if err != nil {
			t.Fatalf("CompilePathMatcher(%q): %v", tc.pattern, err)
		}
		if got := match(tc.path); got != tc.want {
			t.Errorf("CompilePathMatcher(%q)(%q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
	if got := ApplyStripPrefix("/API/users", "/api"); got != "/users" {
		t.Errorf("ApplyStripPrefix(/API/users, /api) = %q, want /users", got)
	}
}
