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
