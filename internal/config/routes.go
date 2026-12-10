package config

import (
	"fmt"
	"net/http"
	pathpkg "path"
	"regexp"
	"strings"
)

// StaticResponse is a fixed HTTP response written directly by Gymbag (Caddy `respond`, nginx `return 200 "..."`).
type StaticResponse struct {
	Status int    `json:"status,omitempty"` // default 200
	Body   string `json:"body,omitempty"`
}

// RedirectTarget is an HTTP redirect (Caddy `redir`, nginx `return 301 ...`, Apache `Redirect`).
//
// To may contain request placeholders that are expanded at request time:
//   - {scheme} request scheme ("https" or "http")
//   - {host}   request host (without port)
//   - {uri}    request path + "?" + query (after StripPrefix, if any)
//   - {path}   request path (after StripPrefix, if any)
//   - {query}  raw query string (without "?")
type RedirectTarget struct {
	To   string `json:"to"`
	Code int    `json:"code,omitempty"` // default 302
}

// RouteConfig is a path-matched handler inside a site. Routes are evaluated in order; the first route whose
// Path matches handles the request. Requests that match no route fall through to the site's Upstreams
// (or receive 404 when the site has no Upstreams).
//
// Exactly one handler must be set: Upstreams (reverse proxy), Root (static file server), Respond, or Redirect.
//
// Path matcher syntax (see CompilePathMatcher):
//   - "" or "*" or "/*"   matches every request path
//   - "/api/*", "*.php"   glob; "*" matches any sequence of characters (including "/")
//   - "~^/v[0-9]+/"       regular expression (Go RE2 syntax) after the leading "~"
//   - "/exact"            exact path match
//
// Matching ignores case and uses CanonicalMatchPath, because many backends (Express, ASP.NET Core, IIS, and
// files on case-insensitive filesystems) serve "/ADMIN" as "/admin". A regex can opt back into case-sensitive
// matching with "(?-i)".
type RouteConfig struct {
	Path        string   `json:"path,omitempty"`
	StripPrefix string   `json:"strip_prefix,omitempty"` // removed from the request path before proxying / file lookup / placeholders
	Upstreams   []string `json:"upstreams,omitempty"`

	Root     string   `json:"root,omitempty"`     // static file server root directory
	Index    []string `json:"index,omitempty"`    // directory index files (default ["index.html"])
	Browse   bool     `json:"browse,omitempty"`   // allow directory listings when no index file exists
	Fallback string   `json:"fallback,omitempty"` // file (relative to Root) served when the requested file is missing, e.g. "/index.html" for SPAs

	Respond  *StaticResponse `json:"respond,omitempty"`
	Redirect *RedirectTarget `json:"redirect,omitempty"`

	// Headers mutates response headers. A key prefixed with "-" deletes that header (value ignored);
	// any other key sets (replaces) the header to the given value.
	Headers map[string]string `json:"headers,omitempty"`

	// Auth configures per-route forward authentication (overrides any site-level Auth when set).
	Auth *ForwardAuthConfig `json:"auth,omitempty"`
}

// HandlerKind reports which handler the route uses: "proxy", "static", "respond", "redirect", or "" if none.
func (r RouteConfig) HandlerKind() string {
	switch {
	case len(r.Upstreams) > 0:
		return "proxy"
	case r.Root != "":
		return "static"
	case r.Respond != nil:
		return "respond"
	case r.Redirect != nil:
		return "redirect"
	default:
		return ""
	}
}

// Clone returns a deep copy of the route.
func (r RouteConfig) Clone() RouteConfig {
	out := r
	out.Upstreams = append([]string(nil), r.Upstreams...)
	out.Index = append([]string(nil), r.Index...)
	if r.Respond != nil {
		v := *r.Respond
		out.Respond = &v
	}
	if r.Redirect != nil {
		v := *r.Redirect
		out.Redirect = &v
	}
	out.Headers = cloneHeaderMap(r.Headers)
	out.Auth = r.Auth.Clone()
	return out
}

func cloneHeaderMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Validate normalizes and checks the route.
func (r *RouteConfig) Validate() error {
	r.Path = strings.TrimSpace(r.Path)
	if r.Path == "*" || r.Path == "/*" {
		r.Path = ""
	}
	if _, err := CompilePathMatcher(r.Path); err != nil {
		return err
	}
	r.StripPrefix = strings.TrimSpace(r.StripPrefix)
	if r.StripPrefix != "" && !strings.HasPrefix(r.StripPrefix, "/") {
		return fmt.Errorf("route strip_prefix %q must start with '/'", r.StripPrefix)
	}

	handlers := 0
	if len(r.Upstreams) > 0 {
		handlers++
		normalized := make([]string, 0, len(r.Upstreams))
		for _, raw := range r.Upstreams {
			u, err := NormalizeUpstream(raw, "route upstream")
			if err != nil {
				return err
			}
			normalized = append(normalized, u)
		}
		r.Upstreams = normalized
	}
	r.Root = strings.TrimSpace(r.Root)
	if r.Root != "" {
		handlers++
		for _, idx := range r.Index {
			if strings.TrimSpace(idx) == "" || strings.ContainsAny(idx, "/\\") {
				return fmt.Errorf("route index file %q must be a plain file name", idx)
			}
		}
		if r.Fallback != "" && !strings.HasPrefix(r.Fallback, "/") {
			r.Fallback = "/" + r.Fallback
		}
	} else if len(r.Index) > 0 || r.Browse || r.Fallback != "" {
		return fmt.Errorf("route index, browse, and fallback require root")
	}
	if r.Respond != nil {
		handlers++
		if r.Respond.Status == 0 {
			r.Respond.Status = http.StatusOK
		}
		if r.Respond.Status < 100 || r.Respond.Status > 599 {
			return fmt.Errorf("route respond status %d must be between 100 and 599", r.Respond.Status)
		}
	}
	if r.Redirect != nil {
		handlers++
		r.Redirect.To = strings.TrimSpace(r.Redirect.To)
		if r.Redirect.To == "" {
			return fmt.Errorf("route redirect requires a target")
		}
		if r.Redirect.Code == 0 {
			r.Redirect.Code = http.StatusFound
		}
		if r.Redirect.Code < 300 || r.Redirect.Code > 399 {
			return fmt.Errorf("route redirect code %d must be a 3xx status", r.Redirect.Code)
		}
	}
	if handlers == 0 {
		return fmt.Errorf("route %q requires one handler: upstreams, root, respond, or redirect", r.Path)
	}
	if handlers > 1 {
		return fmt.Errorf("route %q must use exactly one handler (upstreams, root, respond, or redirect)", r.Path)
	}
	if err := validateHeaderMap(r.Headers); err != nil {
		return err
	}
	if r.Auth != nil {
		return r.Auth.Validate()
	}
	return nil
}

func validateHeaderMap(h map[string]string) error {
	for k, v := range h {
		name := strings.TrimSpace(k)
		if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "+") {
			name = strings.TrimSpace(name[1:])
		}
		if name == "" {
			return fmt.Errorf("header name must not be empty")
		}
		if strings.ContainsAny(name, " \t\r\n:") || containsCtl(v) {
			return fmt.Errorf("invalid header %q", k)
		}
	}
	return nil
}

func containsCtl(s string) bool {
	for _, c := range s {
		if (c < 0x20 && c != '\t') || c == 0x7f {
			return true
		}
	}
	return false
}

// CompilePathMatcher compiles a route path pattern into a matcher function. See RouteConfig for syntax.
func CompilePathMatcher(pattern string) (func(string) bool, error) {
	p := strings.TrimSpace(pattern)
	switch {
	case p == "" || p == "*" || p == "/*":
		return func(string) bool { return true }, nil
	case strings.HasPrefix(p, "~"):
		expr := strings.TrimPrefix(p, "~")
		if expr == "" {
			return nil, fmt.Errorf("route path regex must not be empty")
		}
		if _, err := regexp.Compile(expr); err != nil {
			return nil, fmt.Errorf("invalid route path regex %q: %w", expr, err)
		}
		re, err := regexp.Compile("(?i)" + expr)
		if err != nil {
			return nil, fmt.Errorf("invalid route path regex %q: %w", expr, err)
		}
		return re.MatchString, nil
	case strings.Contains(p, "*"):
		if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "*") {
			return nil, fmt.Errorf("route path %q must start with '/', '*', or '~'", p)
		}
		parts := strings.Split(p, "*")
		for i := range parts {
			parts[i] = regexp.QuoteMeta(parts[i])
		}
		// (?s) lets "*" span "\n": otherwise "/admin/users%0A" escapes an "/admin/*" auth route.
		// (?i) stops "/ADMIN/users" from escaping it on case-insensitive backends.
		re := regexp.MustCompile("(?is)^" + strings.Join(parts, ".*") + "$")
		return re.MatchString, nil
	default:
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("route path %q must start with '/', '*', or '~'", p)
		}
		return func(s string) bool { return strings.EqualFold(s, p) }, nil
	}
}

// CanonicalMatchPath returns the form of a request path that route, auth, and WAF rule matching use: '\' counts
// as '/', ";parameters" are dropped from each segment, runs of '/' are merged, and "." and ".." segments are
// resolved, the way nginx (merge_slashes), Apache, Tomcat, Jetty, Spring, Rails, and IIS resolve a path before
// routing it. A trailing slash is kept. Requests are still forwarded with their original path; this only stops
// "//admin/users", "/./admin/users", or "/admin;x/users" from slipping past an "/admin/*" matcher while the
// backend serves them as "/admin/users".
//
// Only servlet containers (Tomcat, Jetty, Spring) drop ";parameters"; other backends resolve "/public;x/secret"
// to a path that is not under "/public/". Gymbag can't tell which kind of backend it fronts, so when a path has
// parameters, access decisions also consider CanonicalPath: an auth exception or WAF allow rule only applies when
// it covers both forms, and a protection applies when it covers either.
func CanonicalMatchPath(p string) string {
	if strings.HasPrefix(p, "/") && strings.IndexByte(p, ';') >= 0 {
		p = stripPathParameters(strings.ReplaceAll(p, "\\", "/"))
	}
	return CanonicalPath(p)
}

// CanonicalPath is CanonicalMatchPath without dropping ";parameters". It is the form a request is forwarded with
// after strip_prefix, so parameters such as ";jsessionid=..." still reach the backend, which resolves the path to
// the same one the route matched.
func CanonicalPath(p string) string {
	if !strings.HasPrefix(p, "/") || !needsCanonicalPath(p) {
		return p
	}
	p = strings.ReplaceAll(p, "\\", "/")
	trailing := strings.HasSuffix(p, "/") || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..")
	cleaned := pathpkg.Clean(p)
	if trailing && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned
}

func needsCanonicalPath(p string) bool {
	return strings.Contains(p, "//") || strings.Contains(p, "/./") || strings.Contains(p, "/../") ||
		strings.ContainsRune(p, '\\') || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..")
}

// stripPathParameters removes ";parameters" from every path segment ("/a;x=1/b;y" -> "/a/b"), as servlet
// containers do before mapping a request ("..;" becomes "..").
func stripPathParameters(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for i := 0; i < len(p); {
		if p[i] != ';' {
			b.WriteByte(p[i])
			i++
			continue
		}
		next := strings.IndexByte(p[i:], '/')
		if next < 0 {
			break
		}
		i += next
	}
	return b.String()
}

// ApplyStripPrefix removes prefix from path. The result always starts with "/".
func ApplyStripPrefix(path, prefix string) string {
	if prefix == "" {
		return path
	}
	// Routes match case-insensitively, so strip the prefix the same way ("/API/x" on an "/api" prefix -> "/x").
	if rest, ok := cutPrefixFold(path, prefix); ok {
		path = rest
	} else if rest, ok := cutPrefixFold(path, strings.TrimRight(prefix, "/")); ok {
		path = rest
	} else if rest, ok := cutSegmentsIgnoringParameters(path, prefix); ok {
		path = rest
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

// cutSegmentsIgnoringParameters removes prefix from path segment by segment, comparing each segment without its
// ";parameters", which is how the route matched it: "/api;x/v1/cart" on the prefix "/api/v1" becomes "/cart", the
// path a servlet container would also see after the prefix. Otherwise a route such as "/api*" would forward
// "/api;x/v1/cart" unstripped, and the backend would serve "/api/v1/cart" instead of "/cart". Parameters on the
// remaining segments are kept.
func cutSegmentsIgnoringParameters(path, prefix string) (string, bool) {
	if strings.IndexByte(path, ';') < 0 {
		return path, false
	}
	want := strings.FieldsFunc(prefix, func(r rune) bool { return r == '/' })
	if len(want) == 0 {
		return path, false
	}
	rest := strings.TrimPrefix(path, "/")
	for i, w := range want {
		seg, after, more := strings.Cut(rest, "/")
		if name, _, _ := strings.Cut(seg, ";"); !strings.EqualFold(name, w) {
			return path, false
		}
		if !more {
			if i != len(want)-1 {
				return path, false
			}
			return "/", true
		}
		rest = after
	}
	return "/" + rest, true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}
