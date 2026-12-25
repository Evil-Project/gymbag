package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	pathpkg "path"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"gymbag/internal/clientip"
	"gymbag/internal/config"
	"gymbag/internal/host"
	"gymbag/internal/httpapi"
	"gymbag/internal/proxy"
	"gymbag/internal/waf"
	"gymbag/internal/waf/captcha"
)

// ACMEChallengeLookup looks up HTTP-01 validation tokens (ISP).
type ACMEChallengeLookup interface {
	Lookup(token string) (string, bool)
}

// WriteACMEChallenge serves GET/HEAD /.well-known/acme-challenge/{token}.
func WriteACMEChallenge(w http.ResponseWriter, r *http.Request, board ACMEChallengeLookup, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	authz, ok := board.Lookup(token)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(authz))
	}
}

// HTTPForwarder streams HTTP requests to per-site upstreams.
type HTTPForwarder interface {
	Forward(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, clientIP, scheme string)
	ForwardUpstream(
		w http.ResponseWriter,
		r *http.Request,
		domain string,
		up proxy.ParsedUpstream,
		reqPath, clientIP, scheme string,
		headerSets ...map[string]string,
	)
}

// WebSocketForwarder tunnels upgraded WebSocket connections to per-site upstreams.
type WebSocketForwarder interface {
	Forward(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, clientIP, scheme string)
	ForwardUpstream(w http.ResponseWriter, r *http.Request, domain, upstreamBase, reqPath, clientIP, scheme string)
}

// CaptchaVerifier checks one provider token against the routed host and client.
type CaptchaVerifier interface {
	Verify(ctx context.Context, cfg config.VerificationConfig, hostname, ip, token string) (bool, error)
}

// GatewayHandler handles ACME challenges, RESTful WAF verification endpoints, static assets,
// WebSocket upgrades, and HTTP reverse proxying.
type GatewayHandler struct {
	captcha        CaptchaVerifier
	challenges     waf.ChallengeManager
	clearance      waf.ClearanceManager
	httpProxy      HTTPForwarder
	wsProxy        WebSocketForwarder
	acmeBoard      ACMEChallengeLookup
	trustedProxies []netip.Prefix
	auth           *ForwardAuthenticator
	assets         *waf.AssetStore
}

// NewGatewayHandler constructs the core HTTPS GatewayHandler.
func NewGatewayHandler(
	challenges waf.ChallengeManager,
	clearance waf.ClearanceManager,
	httpProxy HTTPForwarder,
	wsProxy WebSocketForwarder,
	acmeBoard ACMEChallengeLookup,
	trustedProxies []netip.Prefix,
) *GatewayHandler {
	return &GatewayHandler{
		captcha:        captcha.NewVerifier(),
		challenges:     challenges,
		clearance:      clearance,
		httpProxy:      httpProxy,
		wsProxy:        wsProxy,
		acmeBoard:      acmeBoard,
		trustedProxies: trustedProxies,
	}
}

// SetAuthenticator configures the verifier used by ServeRouted. Protected paths fail closed without one.
func (g *GatewayHandler) SetAuthenticator(auth *ForwardAuthenticator) {
	g.auth = auth
}

// SetAssets configures the custom mascot asset store served on /.waf/assets/*.
func (g *GatewayHandler) SetAssets(assets *waf.AssetStore) {
	g.assets = assets
}

func (g *GatewayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := siteRouteFromContext(r.Context())
	if route == nil {
		http.Error(w, "Invalid host header", http.StatusBadRequest)
		return
	}
	clientIP := ResolveClientIP(r, g.trustedProxies)
	g.ServeRouted(w, r, route, host.FromHeader(r.Host), clientIP, proxy.IsWebSocketUpgrade(r))
}

// ServeRouted serves a request whose route, normalized host, client IP, and WebSocket upgrade state
// have already been resolved by the fused gateway fast path.
func (g *GatewayHandler) ServeRouted(
	w http.ResponseWriter,
	r *http.Request,
	route *proxy.SiteRoute,
	hostName, clientIP string,
	isWS bool,
) {
	path := r.URL.Path
	if path == "" {
		path = "/"
	}

	// Fast prefix check: internal endpoints all start with "/."
	if len(path) >= 2 && path[0] == '/' && path[1] == '.' {
		// 1. ACME HTTP-01 challenge endpoint
		if token, ok := strings.CutPrefix(path, "/.well-known/acme-challenge/"); ok {
			if token != "" && !strings.Contains(token, "/") && g.acmeBoard != nil {
				if _, found := g.acmeBoard.Lookup(token); found {
					WriteACMEChallenge(w, r, g.acmeBoard, token)
					return
				}
			}
		}

		// 2. WAF internal & RESTful endpoints (/.waf/*)
		if strings.HasPrefix(path, "/.waf/") || path == "/.waf" {
			g.serveWAFEndpoint(w, r, route, path, hostName, clientIP)
			return
		}
	}

	// Drop headers a client could use to override what the backend believes about the request (path, scheme,
	// client IP) before they reach forward auth or the upstream.
	proxy.SanitizeRequestHeaders(r.Header, clientip.IsTrusted(stripPort(r.RemoteAddr), g.trustedProxies))

	scheme := RequestScheme(r)
	// Match on the canonical path so "//admin" or "/./admin" cannot dodge a route (and its auth) that the
	// backend would still resolve them to; the request itself is forwarded unchanged.
	matchPath := config.CanonicalMatchPath(path)
	matched := route.MatchRoute(matchPath)
	// Backends other than servlet containers keep ";parameters", so they resolve the request to its literal path.
	// If that path selects a differently configured route, Gymbag can't know which route's auth and handler the
	// backend's view of the request deserves, so it refuses the request instead of guessing.
	if literal := config.CanonicalPath(path); literal != matchPath {
		if other := route.MatchRoute(literal); other != matched && !sameRouteHandling(matched, other) {
			http.Error(w, "ambiguous path parameters", http.StatusBadRequest)
			return
		}
	}

	// 3. Forward authentication (Authelia / forward_auth)
	effectiveAuth := route.Auth
	if matched != nil && matched.Auth != nil {
		effectiveAuth = matched.Auth
	}
	if effectiveAuth != nil {
		authedReq, ok := g.auth.Authenticate(w, r, effectiveAuth, hostName, clientIP, scheme)
		if !ok {
			return
		}
		r = authedReq
	}

	// 4. Path-matched routes (proxy, static files, respond, redirect)
	if matched != nil {
		g.serveCompiledRoute(w, r, route, matched, path, hostName, clientIP, scheme, isWS)
		return
	}

	// 5. Fallback when no site-wide upstreams are configured
	if len(route.Config.Upstreams) == 0 {
		proxy.ApplyResponseHeaders(w.Header(), route.Config.Headers)
		http.NotFound(w, r)
		return
	}

	// 6. WebSocket upgrade tunnel
	if isWS {
		g.wsProxy.Forward(w, r, route, clientIP, scheme)
		return
	}

	// 7. Streaming HTTP reverse proxy
	g.httpProxy.Forward(w, r, route, clientIP, scheme)
}

// sameRouteHandling reports whether routes a and b handle a request identically: same handler, auth, headers, and
// strip_prefix, differing at most in the path they match. A nil route (fall through to the site's upstreams) only
// matches another nil route.
func sameRouteHandling(a, b *proxy.CompiledRoute) bool {
	if a == nil || b == nil {
		return a == b
	}
	ac, bc := a.Config, b.Config
	ac.Path, bc.Path = "", ""
	return reflect.DeepEqual(ac, bc)
}

func (g *GatewayHandler) serveCompiledRoute(
	w http.ResponseWriter,
	r *http.Request,
	site *proxy.SiteRoute,
	matched *proxy.CompiledRoute,
	origPath, hostName, clientIP, scheme string,
	isWS bool,
) {
	rc := matched.Config
	effPath := origPath
	if rc.StripPrefix != "" {
		// Strip from the canonical path, so "//api/x" behaves like "/api/x". Unlike the path used for route
		// matching it keeps ";parameters" (e.g. ";jsessionid="), which the backend still needs.
		effPath = config.ApplyStripPrefix(config.CanonicalPath(origPath), rc.StripPrefix)
	}

	switch rc.HandlerKind() {
	case "redirect":
		target := expandRedirectPlaceholders(rc.Redirect.To, scheme, hostName, effPath, r.URL.RawQuery)
		proxy.ApplyResponseHeaders(w.Header(), site.Config.Headers)
		proxy.ApplyResponseHeaders(w.Header(), rc.Headers)
		http.Redirect(w, r, target, rc.Redirect.Code)

	case "respond":
		proxy.ApplyResponseHeaders(w.Header(), site.Config.Headers)
		proxy.ApplyResponseHeaders(w.Header(), rc.Headers)
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.WriteHeader(rc.Respond.Status)
		if r.Method != http.MethodHead && rc.Respond.Body != "" {
			_, _ = io.WriteString(w, rc.Respond.Body)
		}

	case "static":
		serveStaticRoute(w, r, rc, effPath, site.Config.Headers)

	case "proxy":
		reqPath := effPath
		if rc.StripPrefix == "" && r.URL.RawPath != "" {
			reqPath = r.URL.RawPath
		} else if reqPath != "" && strings.ContainsAny(reqPath, " %?#") {
			// Escape if needed; leave clean paths untouched.
			u := *r.URL
			u.Path = reqPath
			reqPath = u.EscapedPath()
		}
		if isWS {
			g.wsProxy.ForwardUpstream(w, r, site.Config.Domain, matched.NextUpstream(), reqPath, clientIP, scheme)
			return
		}
		g.httpProxy.ForwardUpstream(w, r, site.Config.Domain, matched.NextParsedUpstream(), reqPath, clientIP, scheme, site.Config.Headers, rc.Headers)
	}
}

func expandRedirectPlaceholders(target, scheme, hostName, effPath, rawQuery string) string {
	uri := effPath
	if rawQuery != "" {
		uri += "?" + rawQuery
	}
	repl := strings.NewReplacer(
		"{scheme}", scheme,
		"{host}", hostName,
		"{uri}", uri,
		"{path}", effPath,
		"{query}", rawQuery,
	)
	expanded := repl.Replace(target)
	// Request data must not turn a template into a protocol-relative URL. A template the operator wrote as
	// protocol-relative (e.g. "//cdn.example.net{path}") is kept as written.
	if collapseLeadingSlashes(target) == target {
		expanded = collapseLeadingSlashes(expanded)
	}
	return expanded
}

// collapseLeadingSlashes reduces the leading run of '/', '\', and ASCII tab/newline in p to a single '/'.
// Browsers drop tab/newline from URLs and treat '\' as '/', so an expanded redirect such as "//evil.example",
// "/\evil.example", or "/\t/evil.example" (from templates like "{path}/", "{uri}", or "{query}") would
// otherwise send the browser to another host.
func collapseLeadingSlashes(p string) string {
	trimmed := strings.TrimLeft(p, "/\\\t\r\n")
	if n := len(p) - len(trimmed); n == 0 || (n == 1 && p[0] == '/') {
		return p
	}
	return "/" + trimmed
}

// staticPath cleans a request path for a static file route and returns its root-relative form ("." for the root)
// and the cleaned URL path. Paths with NUL bytes are rejected.
func staticPath(urlPath string) (rel, cleaned string, ok bool) {
	if strings.ContainsRune(urlPath, 0) {
		return "", "", false
	}
	cleaned = pathpkg.Clean("/" + urlPath)
	rel = strings.TrimPrefix(cleaned, "/")
	if rel == "" {
		rel = "."
	}
	return rel, cleaned, true
}

// isHiddenName reports whether a path segment names a dotfile or dot-directory (.git, .env, .htpasswd) that static
// routes never serve. /.well-known stays reachable for security.txt and similar files.
func isHiddenName(name string) bool {
	return len(name) > 1 && name[0] == '.' && name != ".." && name != ".well-known"
}

// hasHiddenSegment reports whether any segment of p is hidden. '\' separates segments too, because os.Root
// treats it as a separator on Windows ("/assets\.env").
func hasHiddenSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, isPathSeparator) {
		if isHiddenName(seg) {
			return true
		}
	}
	return false
}

func isPathSeparator(r rune) bool { return r == '/' || r == '\\' }

// isOSPathSeparator reports whether r separates path elements for os.Root on this platform: '/' everywhere, and
// '\\' as well on Windows.
func isOSPathSeparator(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(uint8(r)) }

// maxStaticSymlinks bounds symlink resolution in openVisible, like the kernel's ELOOP limit.
const maxStaticSymlinks = 40

var (
	// errHiddenFile means a static route refused a path because it is, or leads through a symlink to, a dotfile.
	errHiddenFile = errors.New("static routes do not serve dotfiles")
	// errStaticPathChanged means a path component was replaced while openVisible was opening it.
	errStaticPathChanged = errors.New("static file path changed while it was opened")
	errStaticLinkLoop    = errors.New("too many symbolic links")
	// errStaticNotServable means a path names something other than a regular file or directory (a FIFO, socket,
	// or device), or uses a file as a directory. Such paths are never opened: opening a FIFO blocks.
	errStaticNotServable = errors.New("not a regular file or directory")
)

// staticOpenHook, when a test sets it, runs between openVisible's check of a path component and its open, so the
// test can replace the component in that window.
var staticOpenHook func(name string)

// openVisible opens name (relative to root) for a static route. It resolves symlinks itself, so the dotfile rule
// applies to what is actually opened: every name on the way, including symlink targets, must be visible
// ("config -> .env" is refused). Each directory is opened as its own os.Root and the final file is opened from it,
// and both are compared with what Lstat saw, so replacing a symlink between the check and the open can't redirect
// the open to a dotfile, and replacing a file with a FIFO can't block it. Like os.Root, it refuses links that leave the root; ordinary links inside it still work.
func openVisible(root *os.Root, name string) (*os.File, error) {
	if hasHiddenSegment(name) {
		return nil, errHiddenFile
	}
	dirs := []*os.Root{root}
	defer func() {
		for _, d := range dirs[1:] {
			_ = d.Close()
		}
	}()
	pending := strings.FieldsFunc(name, isOSPathSeparator)
	links := 0
	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		switch seg {
		case ".":
			continue
		case "..":
			if len(dirs) == 1 {
				return nil, fs.ErrNotExist // would leave the root
			}
			_ = dirs[len(dirs)-1].Close()
			dirs = dirs[:len(dirs)-1]
			continue
		}
		if isHiddenName(seg) {
			return nil, errHiddenFile
		}
		dir := dirs[len(dirs)-1]
		info, err := dir.Lstat(seg)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if links++; links > maxStaticSymlinks {
				return nil, errStaticLinkLoop
			}
			target, err := dir.Readlink(seg)
			if err != nil {
				return nil, err
			}
			if target == "" || filepath.IsAbs(target) || isOSPathSeparator(rune(target[0])) {
				return nil, fs.ErrNotExist // os.Root refuses absolute links as well
			}
			pending = append(strings.FieldsFunc(target, isOSPathSeparator), pending...)
			continue
		}
		if staticOpenHook != nil {
			staticOpenHook(seg)
		}
		if len(pending) == 0 {
			if !info.Mode().IsRegular() && !info.IsDir() {
				return nil, errStaticNotServable
			}
			// Open without blocking: if seg was replaced with a FIFO since Lstat, a blocking open would wait for a
			// writer before the identity check below could refuse it.
			f, err := dir.OpenFile(seg, os.O_RDONLY|staticOpenNonblock, 0)
			if err != nil {
				return nil, err
			}
			if st, err := f.Stat(); err != nil || !os.SameFile(st, info) {
				_ = f.Close()
				return nil, errStaticPathChanged
			}
			return f, nil
		}
		if !info.IsDir() {
			return nil, errStaticNotServable
		}
		// "seg/." makes os.Root open seg as a directory (O_DIRECTORY on Unix), so a FIFO swapped in since Lstat fails
		// at once instead of blocking the open.
		sub, err := dir.OpenRoot(seg + "/.")
		if err != nil {
			return nil, err
		}
		if st, err := sub.Stat("."); err != nil || !os.SameFile(st, info) {
			_ = sub.Close()
			return nil, errStaticPathChanged
		}
		dirs = append(dirs, sub)
	}
	return dirs[len(dirs)-1].Open(".")
}

// hiddenFilterFS serves a directory tree to http.FileServerFS through openVisible, so neither direct requests nor
// directory listings expose dotfiles or symlinks that lead to them.
type hiddenFilterFS struct{ root *os.Root }

func (h hiddenFilterFS) Open(name string) (fs.File, error) {
	f, err := openVisible(h.root, name)
	if err != nil {
		if errors.Is(err, errHiddenFile) || errors.Is(err, errStaticPathChanged) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	if info, statErr := f.Stat(); statErr == nil && info.IsDir() {
		return hiddenFilterDir{File: f, root: h.root, dir: name}, nil
	}
	return f, nil
}

type hiddenFilterDir struct {
	*os.File
	root *os.Root
	dir  string
}

func (d hiddenFilterDir) ReadDir(n int) ([]fs.DirEntry, error) {
	entries, err := d.File.ReadDir(n)
	visible := entries[:0]
	for _, e := range entries {
		if isHiddenName(e.Name()) {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			f, openErr := openVisible(d.root, pathpkg.Join(d.dir, e.Name()))
			if openErr == nil {
				_ = f.Close()
			} else if errors.Is(openErr, errHiddenFile) {
				continue
			}
		}
		visible = append(visible, e)
	}
	return visible, err
}

// serveStaticRoute serves files below rc.Root. Every file is opened through openVisible, so neither ".." nor a
// symlink can reach outside the root, and dotfiles are never served or listed: not by URL, as an index or fallback
// file, or through a symlink.
func serveStaticRoute(w http.ResponseWriter, r *http.Request, rc config.RouteConfig, effPath string, siteHeaders map[string]string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rel, cleanedURLPath, ok := staticPath(effPath)
	if !ok {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	if hasHiddenSegment(cleanedURLPath) {
		http.NotFound(w, r)
		return
	}
	absRoot, err := filepath.Abs(rc.Root)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()

	// serveOpened serves f, which was opened for name. The MIME type comes from name, not from the file a symlink
	// leads to, so "app.js -> build/app.txt" is still served as JavaScript.
	serveOpened := func(f *os.File, st fs.FileInfo, name string) {
		proxy.ApplyResponseHeaders(w.Header(), siteHeaders)
		proxy.ApplyResponseHeaders(w.Header(), rc.Headers)
		http.ServeContent(w, r, pathpkg.Base(name), st.ModTime(), f)
	}
	// serveRegular serves name if it is a visible regular file and reports whether it did.
	serveRegular := func(name string) bool {
		f, err := openVisible(root, name)
		if err != nil {
			return false
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			return false
		}
		serveOpened(f, st, name)
		return true
	}
	serveFallbackOrNotFound := func() {
		if rc.Fallback != "" {
			if fbRel, _, fbOK := staticPath(rc.Fallback); fbOK && serveRegular(fbRel) {
				return
			}
		}
		http.NotFound(w, r)
	}

	f, err := openVisible(root, rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			serveFallbackOrNotFound()
			return
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}

	if info.IsDir() {
		indexes := rc.Index
		if len(indexes) == 0 {
			indexes = []string{"index.html"}
		}
		for _, idx := range indexes {
			if serveRegular(pathpkg.Join(rel, idx)) {
				return
			}
		}
		if rc.Browse {
			proxy.ApplyResponseHeaders(w.Header(), siteHeaders)
			proxy.ApplyResponseHeaders(w.Header(), rc.Headers)
			cloneReq := r.Clone(r.Context())
			u := *r.URL
			u.Path = cleanedURLPath
			if !strings.HasSuffix(u.Path, "/") {
				u.Path += "/"
			}
			u.RawPath = ""
			cloneReq.URL = &u
			http.FileServerFS(hiddenFilterFS{root: root}).ServeHTTP(w, cloneReq)
			return
		}
		serveFallbackOrNotFound()
		return
	}

	serveOpened(f, info, rel)
}

func (g *GatewayHandler) serveWAFEndpoint(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, path, hostName, clientIP string) {
	// Static mascot assets
	if name, ok := strings.CutPrefix(path, "/.waf/assets/"); ok {
		g.serveAsset(w, r, name)
		return
	}
	if name, ok := strings.CutPrefix(path, "/.waf/v1/assets/"); ok {
		g.serveAsset(w, r, name)
		return
	}

	switch path {
	case "/.waf/verify", "/.waf/v1/verifications":
		g.handleVerify(w, r, route, hostName, clientIP)
	case "/.waf/v1/challenges":
		g.handleCreateChallenge(w, r, route, hostName, clientIP)
	case "/.waf/v1/session":
		g.handleSession(w, r, route, hostName, clientIP)
	default:
		httpapi.Error(w, http.StatusNotFound, "not_found", "endpoint not found")
	}
}

func (g *GatewayHandler) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var (
		data        []byte
		contentType string
		etag        string
		ok          bool
	)
	if g.assets != nil {
		data, contentType, etag, ok = g.assets.Lookup(name)
	} else {
		data, contentType, etag, ok = waf.AssetDataWithType(name)
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if contentType == "" {
		contentType = "image/png"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("ETag", etag)
	waf.SetAssetSecurityHeaders(w.Header())
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (g *GatewayHandler) handleVerify(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, hostName, clientIP string) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Allow", "POST, OPTIONS")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		httpapi.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST is required")
		return
	}
	if len(r.Header.Values("Content-Type")) != 0 && !httpapi.IsJSON(r.Header) {
		httpapi.Error(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return
	}

	wafCfg := route.Config.WAF
	provider := wafCfg.EffectiveVerification()
	var accepted bool
	var verifyErr error
	if provider.Method == "pow" {
		sub, errStatus, err := waf.ParseSubmission(r.Body)
		if err != nil {
			httpapi.Error(w, errStatus, "invalid_submission", err.Error())
			return
		}
		accepted, verifyErr = g.challenges.Verify(r.Context(), hostName, clientIP, sub)
		if verifyErr != nil {
			httpapi.Error(w, http.StatusServiceUnavailable, "store_unavailable", "verification store unavailable")
			return
		}
	} else {
		var sub struct {
			Token       string `json:"captcha_token"`
			ChallengeID string `json:"challenge_id,omitempty"`
		}
		if status, err := httpapi.Decode(r.Body, captcha.MaxTokenSize+1024, &sub); err != nil {
			httpapi.Error(w, status, "invalid_submission", "expected a CAPTCHA submission")
			return
		}
		if strings.TrimSpace(sub.Token) == "" || len(sub.Token) > captcha.MaxTokenSize || len(sub.ChallengeID) > 128 {
			httpapi.Error(w, http.StatusUnprocessableEntity, "invalid_submission", "a valid captcha_token is required")
			return
		}
		accepted, verifyErr = g.captcha.Verify(r.Context(), provider, hostName, clientIP, sub.Token)
		if verifyErr != nil {
			httpapi.Error(w, http.StatusServiceUnavailable, "provider_unavailable", "verification provider unavailable")
			return
		}
	}
	if !accepted {
		httpapi.Error(w, http.StatusForbidden, "proof_rejected", "proof rejected")
		return
	}

	cookieVal := g.clearance.Issue(hostName, clientIP, wafCfg.ClearanceTTL)
	http.SetCookie(w, &http.Cookie{
		Name:     wafCfg.CookieName,
		Value:    cookieVal,
		Path:     "/",
		MaxAge:   wafCfg.ClearanceTTL,
		HttpOnly: true,
		Secure:   wafCfg.CookieSecure && RequestScheme(r) == "https",
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	httpapi.Write(w, http.StatusOK, map[string]any{
		"ok":         true,
		"expires_in": wafCfg.ClearanceTTL,
	})
}

func (g *GatewayHandler) handleCreateChallenge(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, hostName, clientIP string) {
	cfg := route.Config.WAF
	provider := cfg.EffectiveVerification()
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		httpapi.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST is required")
		return
	}
	if r.Method == http.MethodGet || provider.Method != "pow" {
		httpapi.Write(w, http.StatusOK, captcha.Describe(provider, cfg.Difficulty))
		return
	}
	chalID, diff, err := g.challenges.Issue(
		r.Context(),
		hostName,
		clientIP,
		route.Config.WAF.Difficulty,
		route.Config.WAF.ChallengeTTL,
	)
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "internal_error", "unable to create challenge")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpapi.Write(w, http.StatusCreated, map[string]any{
		"method":       "pow",
		"challenge_id": chalID,
		"difficulty":   diff,
		"expires_in":   route.Config.WAF.ChallengeTTL,
	})
}

func (g *GatewayHandler) handleSession(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, hostName, clientIP string) {
	wafCfg := route.Config.WAF

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		var cookieVal string
		if c, err := r.Cookie(wafCfg.CookieName); err == nil {
			cookieVal = c.Value
		}
		var (
			cleared   bool
			expiresAt int64
		)
		if !route.Config.Protect {
			cleared = true
		} else if inspector, ok := g.clearance.(waf.ClearanceInspector); ok {
			expiresAt, cleared = inspector.Parse(cookieVal, hostName, clientIP)
		} else {
			cleared = g.clearance.Valid(cookieVal, hostName, clientIP)
		}
		w.Header().Set("Cache-Control", "no-store")
		payload := map[string]any{
			"site":          route.Config.Domain,
			"protected":     route.Config.Protect,
			"verify_level":  int(wafCfg.VerifyLevel),
			"verify_mode":   wafCfg.VerifyLevel.Label(),
			"clearance_ttl": wafCfg.ClearanceTTL,
			"cleared":       cleared,
		}
		if cleared && expiresAt > 0 {
			payload["expires_at"] = time.Unix(expiresAt, 0).UTC().Format(time.RFC3339)
			if rem := expiresAt - time.Now().Unix(); rem >= 0 {
				payload["expires_in"] = rem
			}
		}
		httpapi.Write(w, http.StatusOK, payload)
	case http.MethodDelete:
		http.SetCookie(w, &http.Cookie{
			Name:     wafCfg.CookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   wafCfg.CookieSecure && RequestScheme(r) == "https",
			SameSite: http.SameSiteLaxMode,
		})
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, HEAD, DELETE")
		httpapi.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or DELETE is required")
	}
}
