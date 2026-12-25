package proxy

import (
	"net/url"
	"strings"
	"sync/atomic"

	"gymbag/internal/config"
	"gymbag/internal/host"
	"gymbag/internal/store"
	"gymbag/internal/waf"
)

// ParsedUpstream holds a pre-parsed upstream URL and derived metadata to avoid per-request url.Parse overhead.
type ParsedUpstream struct {
	Raw           string
	URL           *url.URL
	BasePath      string // trimmed escaped base path (e.g. "" or "/app")
	Hostname      string
	EffectivePort string
}

func parseUpstream(raw string) ParsedUpstream {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return ParsedUpstream{Raw: raw}
	}
	return ParsedUpstream{
		Raw:           raw,
		URL:           u,
		BasePath:      strings.TrimRight(u.EscapedPath(), "/"),
		Hostname:      u.Hostname(),
		EffectivePort: effectivePort(u),
	}
}

// HeaderCopyPair maps a canonical auth response header name to a canonical upstream request header name.
type HeaderCopyPair struct {
	Src string
	Dst string
}

// CompiledAuth holds pre-compiled forward-authentication matchers and header copy rules.
type CompiledAuth struct {
	Config      config.ForwardAuthConfig
	EndpointURL string
	CopyPairs   []HeaderCopyPair
	StripDst    []string
	matchPaths  []func(string) bool
	exceptPaths []func(string) bool
}

// AppliesToRequestPath reports whether forward authentication applies to the request path rawPath. The path is
// matched both without ";parameters" (as servlet containers resolve it) and with them (as other backends do), and
// auth applies when either form needs it: a "/public/*" exception must not exempt "/public;x/secret", which a
// non-servlet backend serves from outside "/public/".
func (ca *CompiledAuth) AppliesToRequestPath(rawPath string) bool {
	matchPath := config.CanonicalMatchPath(rawPath)
	if ca.AppliesTo(matchPath) {
		return true
	}
	literal := config.CanonicalPath(rawPath)
	return literal != matchPath && ca.AppliesTo(literal)
}

// AppliesTo reports whether forward authentication applies to the canonical path reqPath.
func (ca *CompiledAuth) AppliesTo(reqPath string) bool {
	if ca == nil {
		return false
	}
	for _, ex := range ca.exceptPaths {
		if ex(reqPath) {
			return false
		}
	}
	if len(ca.matchPaths) == 0 {
		return true
	}
	for _, m := range ca.matchPaths {
		if m(reqPath) {
			return true
		}
	}
	return false
}

func compileAuth(raw *config.ForwardAuthConfig) *CompiledAuth {
	if raw == nil {
		return nil
	}
	cloned := raw.Clone()
	endpoint, err := cloned.EndpointURL()
	if err != nil {
		// Fail closed: an empty endpoint makes every auth subrequest fail with 502 instead of dropping auth.
		endpoint = ""
	}
	pairs := make([]HeaderCopyPair, 0, len(cloned.CopyHeaders))
	stripSeen := make(map[string]struct{}, len(cloned.CopyHeaders))
	var stripDst []string
	for _, entry := range cloned.CopyHeaders {
		src, dst, pErr := config.ParseCopyHeaderMapping(entry)
		if pErr != nil {
			continue
		}
		pairs = append(pairs, HeaderCopyPair{Src: src, Dst: dst})
		if _, ok := stripSeen[dst]; !ok {
			stripSeen[dst] = struct{}{}
			stripDst = append(stripDst, dst)
		}
	}
	var matchFns []func(string) bool
	for _, p := range cloned.Paths {
		if fn, mErr := config.CompilePathMatcher(p); mErr == nil {
			matchFns = append(matchFns, fn)
		}
	}
	var exceptFns []func(string) bool
	for _, p := range cloned.ExceptPaths {
		if fn, mErr := config.CompilePathMatcher(p); mErr == nil {
			exceptFns = append(exceptFns, fn)
		}
	}
	return &CompiledAuth{
		Config:      *cloned,
		EndpointURL: endpoint,
		CopyPairs:   pairs,
		StripDst:    stripDst,
		matchPaths:  matchFns,
		exceptPaths: exceptFns,
	}
}

// CompiledRoute holds a compiled path matcher and pre-parsed upstreams for a RouteConfig.
type CompiledRoute struct {
	Config    config.RouteConfig
	Auth      *CompiledAuth
	match     func(string) bool
	upstreams []ParsedUpstream
	rr        atomic.Uint64
}

// Matches reports whether path matches this compiled route.
func (cr *CompiledRoute) Matches(path string) bool {
	if cr == nil || cr.match == nil {
		return false
	}
	return cr.match(path)
}

// NextUpstream selects the next upstream URL string for this route using lock-free round-robin.
func (cr *CompiledRoute) NextUpstream() string {
	n := len(cr.Config.Upstreams)
	if n == 0 {
		return ""
	}
	if n == 1 {
		return cr.Config.Upstreams[0]
	}
	idx := (cr.rr.Add(1) - 1) % uint64(n)
	return cr.Config.Upstreams[idx]
}

// NextParsedUpstream selects the next pre-parsed upstream for this route using lock-free round-robin.
func (cr *CompiledRoute) NextParsedUpstream() ParsedUpstream {
	n := len(cr.upstreams)
	if n == 0 {
		if len(cr.Config.Upstreams) == 0 {
			return ParsedUpstream{}
		}
		return parseUpstream(cr.NextUpstream())
	}
	if n == 1 {
		return cr.upstreams[0]
	}
	idx := (cr.rr.Add(1) - 1) % uint64(n)
	return cr.upstreams[idx]
}

// SiteRoute bundles a website's immutable SiteConfig, pre-parsed upstreams, compiled routes,
// compiled WAF AccessGate, compiled forward auth, and upstream load-balancer index.
type SiteRoute struct {
	Config    config.SiteConfig
	Gate      waf.AccessGate
	Auth      *CompiledAuth
	Routes    []*CompiledRoute
	upstreams []ParsedUpstream
	rr        atomic.Uint64
}

// MatchRoute returns the first compiled route matching path, or nil if none matches.
func (r *SiteRoute) MatchRoute(path string) *CompiledRoute {
	if r == nil {
		return nil
	}
	for _, cr := range r.Routes {
		if cr.Matches(path) {
			return cr
		}
	}
	return nil
}

// NextUpstream selects the next upstream URL string for this website using lock-free round-robin.
func (r *SiteRoute) NextUpstream() string {
	n := len(r.Config.Upstreams)
	if n == 0 {
		return ""
	}
	if n == 1 {
		return r.Config.Upstreams[0]
	}
	idx := (r.rr.Add(1) - 1) % uint64(n)
	return r.Config.Upstreams[idx]
}

// NextParsedUpstream selects the next pre-parsed upstream using lock-free round-robin.
func (r *SiteRoute) NextParsedUpstream() ParsedUpstream {
	n := len(r.upstreams)
	if n == 0 {
		if len(r.Config.Upstreams) == 0 {
			return ParsedUpstream{}
		}
		return parseUpstream(r.NextUpstream())
	}
	if n == 1 {
		return r.upstreams[0]
	}
	idx := (r.rr.Add(1) - 1) % uint64(n)
	return r.upstreams[idx]
}

type routeSnapshot struct {
	ordered   []*SiteRoute
	exact     map[string]*SiteRoute
	wildcards []*SiteRoute
}

// SiteRouter provides lock-free multi-website lookup and atomic live reconfiguration.
type SiteRouter struct {
	snap atomic.Pointer[routeSnapshot]
}

// NewSiteRouter builds a SiteRouter from sites, rate counter, and clearance token manager.
func NewSiteRouter(sites []config.SiteConfig, counter store.RateCounter, tokens waf.ClearanceManager) *SiteRouter {
	return NewSiteRouterWithProviders(sites, counter, tokens, nil, "verify", nil)
}

// NewSiteRouterWithIntel builds a SiteRouter wired with IP threat & AI crawler intelligence.
func NewSiteRouterWithIntel(
	sites []config.SiteConfig,
	counter store.RateCounter,
	tokens waf.ClearanceManager,
	intel waf.IntelProvider,
	ipSecurityAction string,
) *SiteRouter {
	return NewSiteRouterWithProviders(sites, counter, tokens, intel, ipSecurityAction, nil)
}

// NewSiteRouterWithProviders builds a SiteRouter wired with IP intelligence and remote firewall rules.
func NewSiteRouterWithProviders(
	sites []config.SiteConfig,
	counter store.RateCounter,
	tokens waf.ClearanceManager,
	intel waf.IntelProvider,
	ipSecurityAction string,
	remoteRules waf.RemoteRuleProvider,
) *SiteRouter {
	r := &SiteRouter{}
	r.ReloadWithProviders(sites, counter, tokens, intel, ipSecurityAction, remoteRules)
	return r
}

// Reload atomically replaces the active website routing table without intelligence provider.
func (r *SiteRouter) Reload(sites []config.SiteConfig, counter store.RateCounter, tokens waf.ClearanceManager) {
	r.ReloadWithProviders(sites, counter, tokens, nil, "verify", nil)
}

// ReloadWithIntel atomically replaces the active website routing table and per-site WAF engines.
func (r *SiteRouter) ReloadWithIntel(
	sites []config.SiteConfig,
	counter store.RateCounter,
	tokens waf.ClearanceManager,
	intel waf.IntelProvider,
	ipSecurityAction string,
) {
	r.ReloadWithProviders(sites, counter, tokens, intel, ipSecurityAction, nil)
}

// ReloadWithProviders atomically replaces the active website routing table and per-site WAF engines.
func (r *SiteRouter) ReloadWithProviders(
	sites []config.SiteConfig,
	counter store.RateCounter,
	tokens waf.ClearanceManager,
	intel waf.IntelProvider,
	ipSecurityAction string,
	remoteRules waf.RemoteRuleProvider,
) {
	exact := make(map[string]*SiteRoute, len(sites))
	ordered := make([]*SiteRoute, 0, len(sites))
	var wildcards []*SiteRoute

	for _, site := range sites {
		sc := site.Clone()
		parsed := make([]ParsedUpstream, len(sc.Upstreams))
		for i, u := range sc.Upstreams {
			parsed[i] = parseUpstream(u)
		}
		compiledRoutes := make([]*CompiledRoute, 0, len(sc.Routes))
		for _, rc := range sc.Routes {
			matcher, mErr := config.CompilePathMatcher(rc.Path)
			if mErr != nil {
				matcher = func(string) bool { return false }
			}
			routeUps := make([]ParsedUpstream, len(rc.Upstreams))
			for i, u := range rc.Upstreams {
				routeUps[i] = parseUpstream(u)
			}
			compiledRoutes = append(compiledRoutes, &CompiledRoute{
				Config:    rc,
				Auth:      compileAuth(rc.Auth),
				match:     matcher,
				upstreams: routeUps,
			})
		}
		entry := &SiteRoute{
			Config:    sc,
			Gate:      waf.BuildSiteEngineWithProviders(sc, counter, tokens, intel, ipSecurityAction, remoteRules),
			Auth:      compileAuth(sc.Auth),
			Routes:    compiledRoutes,
			upstreams: parsed,
		}
		ordered = append(ordered, entry)
		norm := host.Normalize(sc.Domain)
		if len(norm) > 2 && norm[:2] == "*." {
			wildcards = append(wildcards, entry)
		} else {
			exact[norm] = entry
		}
	}
	r.snap.Store(&routeSnapshot{
		ordered:   ordered,
		exact:     exact,
		wildcards: wildcards,
	})
}

// Resolve looks up the SiteRoute matching hostHeader. Returns (route, true) if allowed, or (nil, false).
func (r *SiteRouter) Resolve(hostHeader string) (*SiteRoute, bool) {
	route, _, ok := r.ResolveWithHost(hostHeader)
	return route, ok
}

// ResolveWithHost looks up the SiteRoute matching hostHeader and also returns the normalized hostname.
func (r *SiteRouter) ResolveWithHost(hostHeader string) (*SiteRoute, string, bool) {
	s := r.snap.Load()
	if s == nil {
		return nil, "", false
	}
	h := host.FromHeader(hostHeader)
	if h == "" {
		return nil, "", false
	}
	if route, ok := s.exact[h]; ok {
		return route, h, true
	}
	for _, wc := range s.wildcards {
		if host.Covers(wc.Config.Domain, h) {
			return wc, h, true
		}
	}
	return nil, h, false
}

// HasSites reports whether the router has any sites without copying the routing table.
func (r *SiteRouter) HasSites() bool {
	s := r.snap.Load()
	return s != nil && len(s.ordered) > 0
}

// Sites returns independent copies of the configured sites in declaration order.
// Callers may edit them before reloading without changing in-flight requests.
func (r *SiteRouter) Sites() []config.SiteConfig {
	s := r.snap.Load()
	if s == nil {
		return nil
	}
	out := make([]config.SiteConfig, len(s.ordered))
	for i, entry := range s.ordered {
		out[i] = entry.Config.Clone()
	}
	return out
}
