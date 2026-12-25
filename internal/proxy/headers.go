package proxy

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"gymbag/internal/host"
)

func isHopByHopCanonical(k string) bool {
	switch k {
	case "Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Trailers", "Transfer-Encoding", "Upgrade":
		return true
	}
	return false
}

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"trailers":            {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

// ConnectionOptions returns the lower-case hop-by-hop names nominated by
// Connection headers. All forwarding paths must drop these fields.
func ConnectionOptions(h http.Header) map[string]struct{} {
	connVals := h["Connection"]
	if len(connVals) == 0 {
		return nil
	}
	// Fast check: common single "keep-alive" or "close" token has no custom header names to strip.
	if len(connVals) == 1 {
		v := connVals[0]
		if v == "keep-alive" || v == "Keep-Alive" || v == "close" || v == "Close" {
			return nil
		}
	}
	var opts map[string]struct{}
	for _, raw := range connVals {
		for _, part := range strings.Split(raw, ",") {
			tok := strings.ToLower(strings.TrimSpace(part))
			if tok == "" || tok == "keep-alive" || tok == "close" {
				continue
			}
			if opts == nil {
				opts = make(map[string]struct{}, 2)
			}
			opts[tok] = struct{}{}
		}
	}
	return opts
}

// spoofableRequestHeaders are request headers that backends trust to override the path, method, scheme, port, or
// origin of a request (Spring, ASP.NET Core, Rack, Symfony/Laminas, IIS, nginx auth_request). Gymbag is the edge
// and sets the X-Forwarded-* headers it vouches for itself, so a client's versions are dropped.
var spoofableRequestHeaders = []string{
	"Forwarded",
	"X-Forwarded-Port",
	"X-Forwarded-Prefix",
	"X-Forwarded-Server",
	"X-Forwarded-Ssl",
	"X-Forwarded-Scheme",
	"X-Forwarded-Uri",
	"X-Forwarded-Method",
	"Front-End-Https",
	"X-Url-Scheme",
	"X-Original-Url",
	"X-Original-Method",
	"X-Rewrite-Url",
}

// clientIPRequestHeaders carry a client address set by a CDN or load balancer. They are only forwarded when the
// request came from a trusted proxy; Gymbag's own X-Forwarded-For and X-Real-IP always hold the resolved client.
var clientIPRequestHeaders = []string{
	"True-Client-Ip",
	"X-Client-Ip",
	"X-Cluster-Client-Ip",
	"Cf-Connecting-Ip",
	"Fastly-Client-Ip",
}

// proxySetRequestHeaders are overwritten by Gymbag on every forwarded request.
var proxySetRequestHeaders = []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"}

func isSpoofableCanonical(k string) bool {
	switch k {
	case "Forwarded", "X-Forwarded-Port", "X-Forwarded-Prefix", "X-Forwarded-Server", "X-Forwarded-Ssl",
		"X-Forwarded-Scheme", "X-Forwarded-Uri", "X-Forwarded-Method", "Front-End-Https", "X-Url-Scheme",
		"X-Original-Url", "X-Original-Method", "X-Rewrite-Url":
		return true
	}
	return false
}

// SanitizeRequestHeaders removes request headers a client must not be able to pass to a forward-auth service or
// backend: the spoofable forwarding/override headers, client-IP headers unless peerTrusted, and any underscore
// spelling ("X_Forwarded_For", "Remote_User") of a header Gymbag removes, sets, or lists in protected. CGI, WSGI,
// Rack, and PHP map "X-Forwarded-For" and "X_Forwarded_For" to the same HTTP_X_FORWARDED_FOR variable, so an
// underscore variant would otherwise override the value Gymbag vouches for.
func SanitizeRequestHeaders(h http.Header, peerTrusted bool, protected ...string) {
	for _, name := range spoofableRequestHeaders {
		delete(h, name)
	}
	if !peerTrusted {
		for _, name := range clientIPRequestHeaders {
			delete(h, name)
		}
	}
	DeleteUnderscoreVariants(h, spoofableRequestHeaders...)
	DeleteUnderscoreVariants(h, clientIPRequestHeaders...)
	DeleteUnderscoreVariants(h, proxySetRequestHeaders...)
	if len(protected) > 0 {
		DeleteUnderscoreVariants(h, protected...)
	}
}

// DeleteUnderscoreVariants removes headers whose names equal one of names once '_' is read as '-' (matching
// case-insensitively), except the exact canonical names themselves.
func DeleteUnderscoreVariants(h http.Header, names ...string) {
	var victims []string
	for k := range h {
		if strings.IndexByte(k, '_') < 0 {
			continue
		}
		dashed := http.CanonicalHeaderKey(strings.ReplaceAll(k, "_", "-"))
		for _, name := range names {
			if dashed == http.CanonicalHeaderKey(name) {
				victims = append(victims, k)
				break
			}
		}
	}
	for _, k := range victims {
		delete(h, k)
	}
}

// verifiedHeadersKey is the context key for the set of request headers whose values Gymbag set itself.
type verifiedHeadersKey struct{}

// WithVerifiedHeaders returns a context recording that the request headers names (canonical form) hold values
// Gymbag set itself, such as forward-auth copy_headers destinations. The forwarding filters keep these even when
// they are headers a client may not send (X-Original-Url, Forwarded, ...): the gateway has already removed the
// client's own copies before forward auth runs.
func WithVerifiedHeaders(ctx context.Context, names ...string) context.Context {
	if len(names) == 0 {
		return ctx
	}
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		set[http.CanonicalHeaderKey(n)] = struct{}{}
	}
	return context.WithValue(ctx, verifiedHeadersKey{}, set)
}

func verifiedHeaders(ctx context.Context) map[string]struct{} {
	set, _ := ctx.Value(verifiedHeadersKey{}).(map[string]struct{})
	return set
}

// dropSpoofable reports whether a forwarded request must not carry header k: a header clients use to override what
// the backend believes about the request, unless Gymbag set its value itself.
func dropSpoofable(k string, verified map[string]struct{}) bool {
	if !isSpoofableCanonical(k) {
		return false
	}
	_, ok := verified[k]
	return !ok
}

// ForwardRequestHeaders builds sanitized upstream request headers with X-Forwarded-* metadata.
func ForwardRequestHeaders(src http.Header, rawHost, clientIP, scheme string) http.Header {
	return forwardRequestHeaders(src, rawHost, clientIP, scheme, nil)
}

func forwardRequestHeaders(src http.Header, rawHost, clientIP, scheme string, verified map[string]struct{}) http.Header {
	connOpts := ConnectionOptions(src)
	dst := make(http.Header, len(src)+4)
	for k, vals := range src {
		if isHopByHopCanonical(k) || k == "Host" || k == "Content-Length" || dropSpoofable(k, verified) {
			continue
		}
		if len(connOpts) > 0 {
			lower := strings.ToLower(k)
			if _, hop := hopByHopHeaders[lower]; hop || lower == "host" || lower == "content-length" {
				continue
			}
			if _, customHop := connOpts[lower]; customHop {
				continue
			}
		}
		// Copy slice header only when needed; single-element reuse is safe because Transport only reads it.
		dst[k] = vals
	}
	if rawHost != "" {
		dst["X-Forwarded-Host"] = []string{rawHost}
	}
	dst["X-Forwarded-For"] = []string{clientIP}
	dst["X-Real-Ip"] = []string{clientIP}
	dst["X-Forwarded-Proto"] = []string{scheme}
	return dst
}

// PublicOrigin returns the downstream public HTTPS origin for Location header rewriting.
func PublicOrigin(hostHeader string, httpsPort int) string {
	h := host.FormatForURL(host.FromHeader(hostHeader))
	if httpsPort == 443 || httpsPort == 0 {
		return "https://" + h
	}
	return fmt.Sprintf("https://%s:%d", h, httpsPort)
}

// PublicOriginForScheme returns the downstream public origin for Location header rewriting
// using scheme ("http" or "https") and the corresponding listener port.
func PublicOriginForScheme(scheme, hostHeader string, httpPort, httpsPort int) string {
	if strings.EqualFold(scheme, "http") {
		h := host.FormatForURL(host.FromHeader(hostHeader))
		if httpPort == 80 || httpPort == 0 {
			return "http://" + h
		}
		return fmt.Sprintf("http://%s:%d", h, httpPort)
	}
	return PublicOrigin(hostHeader, httpsPort)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "wss") {
		return "443"
	}
	return "80"
}

// RewriteLocation rewrites an upstream redirect Location URL to the public origin when host & port match upstream.
func RewriteLocation(location, upstream, origin string) string {
	if origin == "" {
		return location
	}
	base, err := url.Parse(upstream)
	if err != nil || base.Hostname() == "" {
		return location
	}
	return rewriteLocationParsed(location, base.Hostname(), effectivePort(base), origin)
}

func rewriteLocationParsed(location, baseHost, basePort, origin string) string {
	if origin == "" || baseHost == "" {
		return location
	}
	target, err := url.Parse(location)
	if err != nil || target.Scheme == "" || target.Hostname() == "" {
		return location
	}
	if !strings.EqualFold(target.Hostname(), baseHost) {
		return location
	}
	if effectivePort(target) != basePort {
		return location
	}
	path := target.EscapedPath()
	if path == "" {
		path = "/"
	}
	if target.RawQuery != "" {
		return origin + path + "?" + target.RawQuery
	}
	return origin + path
}

// CopyResponseHeaders copies upstream response headers to dst, stripping hop-by-hop/HSTS/Alt-Svc
// headers, preserving multi-value headers (Set-Cookie), and rewriting Location headers.
func CopyResponseHeaders(dst, src http.Header, upstream, hostHeader string, httpsPort int) {
	copyResponseHeadersParsed(dst, src, parseUpstream(upstream), hostHeader, "https", 80, httpsPort)
}

func copyResponseHeadersParsed(dst, src http.Header, up ParsedUpstream, hostHeader, scheme string, httpPort, httpsPort int) {
	connOpts := ConnectionOptions(src)
	var origin string
	originReady := false

	for k, vals := range src {
		if isHopByHopCanonical(k) || k == "Alt-Svc" || k == "Strict-Transport-Security" {
			continue
		}
		if len(connOpts) > 0 {
			lower := strings.ToLower(k)
			if _, hop := hopByHopHeaders[lower]; hop || lower == "alt-svc" || lower == "strict-transport-security" {
				continue
			}
			if _, customHop := connOpts[lower]; customHop {
				continue
			}
		}
		if k == "Location" {
			if !originReady {
				if hostHeader != "" {
					origin = PublicOriginForScheme(scheme, hostHeader, httpPort, httpsPort)
				}
				originReady = true
			}
			if origin != "" {
				for _, v := range vals {
					dst.Add(k, rewriteLocationParsed(v, up.Hostname, up.EffectivePort, origin))
				}
				continue
			}
		}
		if existing, exists := dst[k]; exists && len(existing) > 0 {
			dst[k] = append(existing, vals...)
		} else {
			dst[k] = vals
		}
	}
}

// BuildUpstreamURL joins a pre-parsed upstream URL with reqPath and rawQuery without calling url.Parse.
func BuildUpstreamURL(up ParsedUpstream, reqPath, rawQuery string) (url.URL, error) {
	if up.URL == nil {
		u, err := UpstreamURL(up.Raw, reqPath, rawQuery)
		if err != nil {
			return url.URL{}, err
		}
		return *u, nil
	}
	suffix := reqPath
	if suffix == "" {
		suffix = "/"
	} else if suffix[0] != '/' {
		suffix = "/" + suffix
	}
	joined := suffix
	if up.BasePath != "" {
		joined = up.BasePath + suffix
	}
	if joined == "" {
		joined = "/"
	}

	out := *up.URL
	if strings.IndexByte(joined, '%') >= 0 {
		out.Path = unescapeOrKeep(joined)
		out.RawPath = joined
	} else {
		out.Path = joined
		out.RawPath = ""
	}
	out.RawQuery = rawQuery
	return out, nil
}

// UpstreamURL joins an upstream base URL with an incoming request path and raw query string.
func UpstreamURL(upstream, reqPath, rawQuery string) (*url.URL, error) {
	base, err := url.Parse(upstream)
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimRight(base.EscapedPath(), "/")
	suffix := reqPath
	if suffix == "" {
		suffix = "/"
	} else if !strings.HasPrefix(suffix, "/") {
		suffix = "/" + suffix
	}
	joined := prefix + suffix
	if joined == "" {
		joined = "/"
	}
	out := *base
	out.Path = unescapeOrKeep(joined)
	out.RawPath = joined
	out.RawQuery = rawQuery
	return &out, nil
}

// WebSocketUpstreamURL builds the ws:// or wss:// upstream URL for a WebSocket upgrade.
func WebSocketUpstreamURL(upstream, reqPath, rawQuery string) (*url.URL, error) {
	u, err := UpstreamURL(upstream, reqPath, rawQuery)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	// Strip default port from Host to match RFC 6455 Host header expectations
	h := host.FormatForURL(u.Hostname())
	p := u.Port()
	if (u.Scheme == "wss" && p == "443") || (u.Scheme == "ws" && p == "80") || p == "" {
		u.Host = h
	} else {
		u.Host = fmt.Sprintf("%s:%s", h, p)
	}
	return u, nil
}

// IsWebSocketUpgrade reports whether r is an HTTP/1.1 WebSocket upgrade handshake. RFC 6455 requires GET; any other
// method with upgrade headers is an ordinary request (whose Upgrade and Connection headers are dropped as hop-by-hop),
// so an OPTIONS "preflight" can't open a tunnel, which always sends GET upstream, and read a GET response through it.
func IsWebSocketUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	upgrades := r.Header["Upgrade"]
	if len(upgrades) == 0 {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(upgrades[0]), "websocket") {
		return false
	}
	for _, raw := range r.Header["Connection"] {
		if strings.EqualFold(strings.TrimSpace(raw), "upgrade") {
			return true
		}
		for _, part := range strings.Split(raw, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "upgrade") {
				return true
			}
		}
	}
	return false
}

// WebSocketForwardHeaders prepares headers for an upstream HTTP/1.1 WebSocket upgrade request.
func WebSocketForwardHeaders(src http.Header, rawHost, clientIP, scheme string) http.Header {
	return webSocketForwardHeaders(src, rawHost, clientIP, scheme, nil)
}

func webSocketForwardHeaders(src http.Header, rawHost, clientIP, scheme string, verified map[string]struct{}) http.Header {
	connOpts := ConnectionOptions(src)
	dst := make(http.Header, len(src)+6)
	for k, vals := range src {
		lower := strings.ToLower(k)
		if lower == "host" || lower == "content-length" || dropSpoofable(http.CanonicalHeaderKey(k), verified) {
			continue
		}
		// Strip hop-by-hop headers except Upgrade/Connection needed for WebSocket handshake
		if lower != "upgrade" && lower != "connection" {
			if _, hop := hopByHopHeaders[lower]; hop {
				continue
			}
			if _, customHop := connOpts[lower]; customHop {
				continue
			}
		}
		copied := make([]string, len(vals))
		copy(copied, vals)
		dst[k] = copied
	}
	dst.Set("Connection", "Upgrade")
	dst.Set("Upgrade", "websocket")
	if rawHost != "" {
		dst.Set("X-Forwarded-Host", rawHost)
	}
	dst.Set("X-Forwarded-For", clientIP)
	dst.Set("X-Real-IP", clientIP)
	dst.Set("X-Forwarded-Proto", scheme)
	return dst
}

func unescapeOrKeep(escapedPath string) string {
	u, err := url.PathUnescape(escapedPath)
	if err != nil {
		return escapedPath
	}
	return u
}

// ApplyResponseHeaders applies header mutations to dst:
//   - "-Name" deletes Name
//   - "+Name" appends value to Name
//   - "Name" sets (replaces) Name
func ApplyResponseHeaders(dst http.Header, mutations map[string]string) {
	for rawKey, val := range mutations {
		k := strings.TrimSpace(rawKey)
		switch {
		case strings.HasPrefix(k, "-"):
			if name := strings.TrimSpace(k[1:]); name != "" {
				dst.Del(name)
			}
		case strings.HasPrefix(k, "+"):
			if name := strings.TrimSpace(k[1:]); name != "" {
				dst.Add(name, val)
			}
		case k != "":
			dst.Set(k, val)
		}
	}
}
