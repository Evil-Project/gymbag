package server

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"

	"gymbag/internal/clientip"
	"gymbag/internal/host"
	"gymbag/internal/proxy"
	"gymbag/internal/waf"
	"gymbag/internal/waf/captcha"
)

type routeCtxKey struct{}

func withSiteRoute(ctx context.Context, route *proxy.SiteRoute) context.Context {
	return context.WithValue(ctx, routeCtxKey{}, route)
}

func siteRouteFromContext(ctx context.Context) *proxy.SiteRoute {
	v, _ := ctx.Value(routeCtxKey{}).(*proxy.SiteRoute)
	return v
}

// ParseTrustedProxies parses IP or CIDR strings into netip.Prefix entries.
func ParseTrustedProxies(rawList []string) []netip.Prefix {
	var out []netip.Prefix
	for _, raw := range rawList {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
			continue
		}
		if addr, err := netip.ParseAddr(s); err == nil {
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	return out
}

// ResolveClientIP extracts the client IP from RemoteAddr, consulting X-Forwarded-For / X-Real-IP
// only when the immediate TCP peer belongs to trustedProxies (see clientip.Resolve).
func ResolveClientIP(r *http.Request, trustedProxies []netip.Prefix) string {
	return clientip.Resolve(stripPort(r.RemoteAddr), r.Header.Values("X-Forwarded-For"), r.Header.Get("X-Real-IP"), trustedProxies)
}

func stripPort(addr string) string {
	if addr == "" {
		return ""
	}
	trimmed := addr
	if trimmed[0] <= ' ' || trimmed[len(trimmed)-1] <= ' ' {
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" {
			return ""
		}
	}
	if trimmed[0] == '[' {
		if end := strings.IndexByte(trimmed, ']'); end > 0 {
			return trimmed[1:end]
		}
	}
	if colon := strings.LastIndexByte(trimmed, ':'); colon > 0 {
		// IPv4:port has a single colon; bare IPv6 has multiple colons without brackets.
		if strings.IndexByte(trimmed[:colon], ':') == -1 {
			return trimmed[:colon]
		}
	}
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.Trim(h, "[]")
	}
	return strings.Trim(trimmed, "[]")
}

// RequestScheme returns "https" for requests that arrived over TLS and "http" otherwise. It deliberately ignores
// r.URL.Scheme: an absolute-form request line ("GET https://host/ HTTP/1.1") sets it on a plain-HTTP connection,
// and would otherwise make Gymbag send X-Forwarded-Proto: https (and HSTS) for an unencrypted request.
func RequestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// ServerHeaderMiddleware sets a consistent Server response header.
func ServerHeaderMiddleware(serverName string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", serverName)
		next.ServeHTTP(w, r)
	})
}

// AllowedHostMiddleware validates the Host header against the configured SiteRouter
// and attaches the matched *proxy.SiteRoute to the request context.
func AllowedHostMiddleware(router *proxy.SiteRouter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := router.Resolve(r.Host)
		if !ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("Invalid host header"))
			return
		}
		next.ServeHTTP(w, r.WithContext(withSiteRoute(r.Context(), route)))
	})
}

// HSTSMiddleware adds Strict-Transport-Security on non-WebSocket HTTP responses when enabled.
func HSTSMiddleware(enabled *atomic.Bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if enabled != nil && enabled.Load() && !proxy.IsWebSocketUpgrade(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func writeSiteChallenge(w http.ResponseWriter, r *http.Request, route *proxy.SiteRoute, hostName, clientIP string, challenges waf.ChallengeManager, pages waf.PageRenderer) {
	cfg := route.Config.WAF
	if provider := cfg.EffectiveVerification(); provider.Method != "pow" {
		captcha.WriteChallenge(w, provider)
		return
	}
	id, diff, err := challenges.Issue(r.Context(), hostName, clientIP, cfg.Difficulty, cfg.ChallengeTTL)
	if err != nil {
		http.Error(w, "failed to issue challenge", http.StatusInternalServerError)
		return
	}
	pages.WriteChallenge(w, id, diff)
}

// WAFMiddleware enforces per-website WAF policies, issuing challenges or block pages as needed.
func WAFMiddleware(
	challenges waf.ChallengeManager,
	pages waf.PageRenderer,
	trustedProxies []netip.Prefix,
	next http.Handler,
) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := siteRouteFromContext(r.Context())
		if route == nil {
			http.Error(w, "Invalid host header", http.StatusBadRequest)
			return
		}

		clientIP := ResolveClientIP(r, trustedProxies)
		var decision waf.Decision
		var hostName string
		if fastGate, ok := route.Gate.(waf.HTTPAccessGate); ok {
			hostName = host.FromHeader(r.Host)
			decision = fastGate.DecideHTTP(r.Context(), r, hostName, clientIP)
		} else {
			incoming := waf.FromHTTPRequest(r, clientIP)
			hostName = incoming.Host
			decision = route.Gate.Decide(r.Context(), incoming)
		}

		if proxy.IsWebSocketUpgrade(r) {
			if decision.Action != waf.ActionAllow {
				status := decision.StatusCode
				if status == 0 {
					status = http.StatusForbidden
				}
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(status)
				_, _ = w.Write([]byte("WebSocket clearance required"))
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		switch decision.Action {
		case waf.ActionDeny:
			pages.WriteReject(w, decision.Reason, decision.StatusCode)
			return
		case waf.ActionChallenge:
			writeSiteChallenge(w, r, route, hostName, clientIP, challenges, pages)
			return
		default:
			next.ServeHTTP(responseWriterFor(decision, w), r)
		}
	})
}

// responseWriterFor returns the writer a request allowed by decision is served through: uncleared CORS preflights
// get their status and headers (the CORS answer) but no body, so OPTIONS cannot be used to fetch content without
// proof of work from backends that serve pages for any method.
func responseWriterFor(decision waf.Decision, w http.ResponseWriter) http.ResponseWriter {
	if decision.Reason == waf.PreflightReason {
		return &bodylessResponseWriter{ResponseWriter: w}
	}
	return w
}

// bodylessResponseWriter passes the status line and headers through and discards the body.
type bodylessResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *bodylessResponseWriter) WriteHeader(code int) {
	if !w.wroteHeader && code >= 200 {
		w.wroteHeader = true
		w.ResponseWriter.Header().Del("Content-Length")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *bodylessResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return len(p), nil
}

// Unwrap lets http.ResponseController reach the underlying writer (Flush).
func (w *bodylessResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
