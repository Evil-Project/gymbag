package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/host"
	"gymbag/internal/httpapi"
	"gymbag/internal/intel"
	"gymbag/internal/mcserver"
	"gymbag/internal/tlsmanager"
	"gymbag/internal/waf"
)

// TLSStatus describes active TLS material, SSL provider configuration, HSTS state, and supported ACME providers.
type TLSStatus struct {
	Mode               string                      `json:"mode"`
	Source             string                      `json:"source"`
	Provider           string                      `json:"provider"`
	ConfiguredProvider string                      `json:"configured_provider,omitempty"`
	CertPath           string                      `json:"cert_path,omitempty"`
	KeyPath            string                      `json:"key_path,omitempty"`
	Issuer             string                      `json:"issuer,omitempty"`
	Subject            string                      `json:"subject,omitempty"`
	DNSNames           []string                    `json:"dns_names,omitempty"`
	SerialNumber       string                      `json:"serial_number,omitempty"`
	NotBefore          *time.Time                  `json:"not_before,omitempty"`
	NotAfter           *time.Time                  `json:"not_after,omitempty"`
	AutoSSL            bool                        `json:"auto_ssl"`
	DirectHTTP         bool                        `json:"direct_http"`
	HSTS               bool                        `json:"hsts"`
	Providers          []tlsmanager.CAProviderInfo `json:"providers"`
}

type configEditor interface {
	Snapshot() config.Config
	ReplaceConfig(next config.Config) error
}

// ConfigController supplies the live services required by NewAdminHandler.
// Site and rule handlers use only its snapshot and replacement operations.
type ConfigController interface {
	configEditor
	TLSSource() string
	TLSStatus() TLSStatus
	RenewTLS(ctx context.Context) (TLSStatus, error)
	IntelStatus() intel.Status
	RefreshIntel(ctx context.Context) intel.Status
	RemoteRulesStatus() waf.RemoteRulesStatus
	RefreshRemoteRules(ctx context.Context) waf.RemoteRulesStatus
}

// SitePatchPayload defines partial update fields for PATCH /api/v1/sites/{domain}.
type SitePatchPayload struct {
	Verification *config.VerificationConfig `json:"verification,omitempty"`
	VerifyMethod *string                    `json:"verify_method,omitempty"`
	Upstreams    *[]string                  `json:"upstreams,omitempty"`
	Routes       *[]config.RouteConfig      `json:"routes,omitempty"`
	Headers      *map[string]string         `json:"headers,omitempty"`
	Auth         *config.ForwardAuthConfig  `json:"auth,omitempty"`
	ClearAuth    bool                       `json:"clear_auth,omitempty"`
	Protect      *bool                      `json:"protect,omitempty"`
	VerifyLevel  *config.VerifyLevel        `json:"verify_level,omitempty"`
	Difficulty   *int                       `json:"difficulty,omitempty"`
	RateLimit    *int                       `json:"rate_limit,omitempty"`
	RateWindow   *int                       `json:"rate_window,omitempty"`
	ChallengeTTL *int                       `json:"challenge_ttl,omitempty"`
	ClearanceTTL *int                       `json:"clearance_ttl,omitempty"`
	CookieName   *string                    `json:"cookie_name,omitempty"`
	CookieSecure *bool                      `json:"cookie_secure,omitempty"`
	DefaultRules *bool                      `json:"default_rules,omitempty"`
	Rules        *[]config.CustomRule       `json:"rules,omitempty"`
	RemoteRules  *[]string                  `json:"remote_rules,omitempty"`
	RuleSources  *[]config.RuleSource       `json:"rule_sources,omitempty"`
	CertFile     *string                    `json:"cert_file,omitempty"`
	KeyFile      *string                    `json:"key_file,omitempty"`
	Mascot       *config.MascotConfig       `json:"mascot,omitempty"`
	ClearMascot  bool                       `json:"clear_mascot,omitempty"`
}

// NewAdminHandler routes /api/v1 requests. It must be wrapped in AdminHostGuard
// and AdminTokenAuth before being exposed to a listener.
func NewAdminHandler(ctrl ConfigController) http.Handler {
	core := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		path := strings.TrimSuffix(r.URL.Path, "/")
		if strings.Contains(r.URL.Path, "//") || strings.Contains(strings.ToLower(r.URL.RawPath), "%2f") {
			httpapi.Error(w, http.StatusNotFound, "not_found", "resource not found")
			return
		}

		switch {
		case path == "/api/v1/health":
			handleAdminHealth(w, r, ctrl)
		case path == "/api/v1/config":
			handleAdminConfig(w, r, ctrl)
		case path == "/api/v1/tls":
			handleAdminTLSStatus(w, r, ctrl)
		case path == "/api/v1/tls/renew":
			handleAdminTLSRenew(w, r, ctrl)
		case path == "/api/v1/intel":
			handleAdminIntelStatus(w, r, ctrl)
		case path == "/api/v1/intel/refresh":
			handleAdminIntelRefresh(w, r, ctrl)
		case path == "/api/v1/rules/remote":
			handleAdminRemoteRulesStatus(w, r, ctrl)
		case path == "/api/v1/rules/remote/refresh":
			handleAdminRemoteRulesRefresh(w, r, ctrl)
		case path == "/api/v1/minecraft/console":
			handleAdminMinecraftConsole(w, r, ctrl)
		case path == "/api/v1/sites":
			handleAdminSitesCollection(w, r, ctrl)
		case strings.HasPrefix(path, "/api/v1/sites/"):
			rest := strings.TrimPrefix(path, "/api/v1/sites/")
			parts := strings.Split(rest, "/")
			domain := host.Normalize(parts[0])
			if domain == "" {
				httpapi.Error(w, http.StatusNotFound, "not_found", "resource not found")
				return
			}
			if len(parts) == 1 {
				handleAdminSiteItem(w, r, ctrl, domain)
				return
			}
			if len(parts) == 2 && parts[1] == "rules" {
				handleAdminSiteRulesCollection(w, r, ctrl, domain)
				return
			}
			if len(parts) == 3 && parts[1] == "rules" && parts[2] != "" {
				handleAdminSiteRuleItem(w, r, ctrl, domain, parts[2])
				return
			}
			httpapi.Error(w, http.StatusNotFound, "not_found", "resource not found")
		default:
			httpapi.Error(w, http.StatusNotFound, "not_found", "endpoint not found")
		}
	})
	return ServerHeaderMiddleware("gymbag", core)
}

// AdminHostGuard protects the Admin API from web pages. It rejects requests whose Host is not an IP
// address, "localhost", or the host of adminAddr, which stops DNS rebinding (an attacker's hostname re-resolved to
// 127.0.0.1 makes the page same-origin with the API), and requests carrying an Origin from another origin. The API
// has no browser UI, so legitimate clients such as curl and the gymbag CLI are unaffected.
func AdminHostGuard(adminAddr string, next http.Handler) http.Handler {
	configured := ""
	if h, _, err := net.SplitHostPort(adminAddr); err == nil {
		configured = host.Normalize(h)
	}
	allowedHost := func(raw string) bool {
		h := host.FromHeader(raw)
		if h == "" {
			return false
		}
		if _, err := netip.ParseAddr(h); err == nil {
			return true
		}
		return h == "localhost" || (configured != "" && h == configured)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Host) {
			httpapi.Error(w, http.StatusForbidden, "forbidden_host", "the Admin API only accepts requests for an IP address, localhost, or the admin_addr host")
			return
		}
		if origins := r.Header.Values("Origin"); len(origins) > 1 || (len(origins) == 1 && !isAdminOrigin(origins[0], r)) {
			httpapi.Error(w, http.StatusForbidden, "forbidden_origin", "cross-origin requests to the Admin API are not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AdminTokenAuth requires an "Authorization: Bearer <token>" header on every Admin API request. The Admin API can
// replace the whole configuration (static file roots, upstreams, rules) and drive the Minecraft console, so on a
// shared host anything that can reach its port, such as another local user, must not get those powers for free.
// token returns the current token; an empty token denies every request.
func AdminTokenAuth(token func() string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := ""
		if token != nil {
			want = token()
		}
		got, ok := bearerToken(r.Header.Get("Authorization"))
		if want == "" || len(r.Header.Values("Authorization")) != 1 || !ok || !constantTimeEqual(got, want) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("WWW-Authenticate", `Bearer realm="gymbag-admin"`)
			httpapi.Error(w, http.StatusUnauthorized, "unauthorized",
				"the Admin API requires an Authorization: Bearer <token> header (admin_token, GYMBAG_ADMIN_TOKEN, or <cert_dir>/admin_token)")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerToken(header string) (string, bool) {
	scheme, tok, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	return tok, tok != ""
}

// constantTimeEqual compares a and b without leaking their contents or lengths through timing.
func constantTimeEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// isAdminOrigin reports whether origin is the Admin API's own origin: same scheme, host and effective port. Only
// comparing hosts would let a page on https://host reach an API on http://host, since both omit default ports.
func isAdminOrigin(origin string, r *http.Request) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(u.Scheme, scheme) && strings.EqualFold(withDefaultPort(u.Host, scheme), withDefaultPort(r.Host, scheme))
}

func withDefaultPort(hostport, scheme string) string {
	if _, _, err := net.SplitHostPort(hostport); err == nil {
		return hostport
	}
	port := "80"
	if scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(strings.Trim(hostport, "[]"), port)
}

// MinecraftServerStatusProvider is an optional interface implemented by Runtime to report
// managed Minecraft server subprocess health in /api/v1/health.
type MinecraftServerStatusProvider interface {
	MinecraftServerStatus() *mcserver.Status
}

// MinecraftConsoleProvider is an optional interface implemented by Runtime to expose the
// managed Minecraft server console stream and command API.
type MinecraftConsoleProvider interface {
	MinecraftServerStatusProvider
	MinecraftConsoleEnabled() bool
	MinecraftConsoleLines(sinceSeq uint64, limit int) []mcserver.ConsoleLine
	MinecraftConsoleSubscribe() ([]mcserver.ConsoleLine, <-chan mcserver.ConsoleLine, func())
	MinecraftSendCommand(cmd string) error
	MinecraftStartServer() error
}

func handleAdminMinecraftConsole(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	prov, ok := ctrl.(MinecraftConsoleProvider)
	if !ok {
		httpapi.Error(w, http.StatusNotFound, "not_found", "no managed Minecraft server is configured (set minecraft.server_jar)")
		return
	}
	st := prov.MinecraftServerStatus()
	if st == nil {
		httpapi.Error(w, http.StatusNotFound, "not_found", "no managed Minecraft server is configured (set minecraft.server_jar)")
		return
	}
	if !prov.MinecraftConsoleEnabled() {
		httpapi.Error(w, http.StatusForbidden, "console_disabled", "Minecraft console is disabled (set minecraft.console to true)")
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		var sinceSeq uint64
		if rawSince := strings.TrimSpace(r.URL.Query().Get("since")); rawSince != "" {
			v, err := strconv.ParseUint(rawSince, 10, 64)
			if err != nil {
				httpapi.Error(w, http.StatusBadRequest, "bad_request", "invalid since sequence number")
				return
			}
			sinceSeq = v
		} else if rawLastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); rawLastID != "" {
			if v, err := strconv.ParseUint(rawLastID, 10, 64); err == nil {
				sinceSeq = v
			}
		}

		limit := 200
		if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
			v, err := strconv.Atoi(rawLimit)
			if err != nil || v < 0 {
				httpapi.Error(w, http.StatusBadRequest, "bad_request", "invalid limit parameter")
				return
			}
			if v > 1000 {
				v = 1000
			}
			limit = v
		}

		streamParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("stream")))
		isSSE := streamParam == "1" || streamParam == "true" ||
			strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
		if isSSE {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("Connection", "keep-alive")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)

			if r.Method == http.MethodHead {
				return
			}
			backlog, ch, unsub := prov.MinecraftConsoleSubscribe()
			defer unsub()
			rc := http.NewResponseController(w)
			var filtered []mcserver.ConsoleLine
			if limit > 0 {
				for _, ev := range backlog {
					if ev.Seq > sinceSeq {
						filtered = append(filtered, ev)
					}
				}
				if len(filtered) > limit {
					filtered = filtered[len(filtered)-limit:]
				}
			}

			lastSentSeq := sinceSeq
			if len(filtered) == 0 {
				_, _ = io.WriteString(w, ": connected\n\n")
			} else {
				for _, ev := range filtered {
					b, _ := json.Marshal(ev)
					if _, err := fmt.Fprintf(w, "id: %d\nevent: console\ndata: %s\n\n", ev.Seq, b); err != nil {
						return
					}
					if ev.Seq > lastSentSeq {
						lastSentSeq = ev.Seq
					}
				}
			}
			_ = rc.Flush()

			keepAlive := time.NewTicker(25 * time.Second)
			defer keepAlive.Stop()
			for {
				select {
				case <-r.Context().Done():
					return
				case ev, open := <-ch:
					if !open {
						return
					}
					if ev.Seq <= lastSentSeq {
						continue
					}
					lastSentSeq = ev.Seq
					b, _ := json.Marshal(ev)
					if _, err := fmt.Fprintf(w, "id: %d\nevent: console\ndata: %s\n\n", ev.Seq, b); err != nil {
						return
					}
					_ = rc.Flush()
				case <-keepAlive.C:
					if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
						return
					}
					_ = rc.Flush()
				}
			}
		}

		var lines []mcserver.ConsoleLine
		if limit > 0 {
			lines = prov.MinecraftConsoleLines(sinceSeq, limit)
		}
		if lines == nil {
			lines = []mcserver.ConsoleLine{}
		}
		httpapi.Write(w, http.StatusOK, map[string]any{
			"running":         st.Running,
			"pid":             st.PID,
			"console_enabled": true,
			"lines":           lines,
		})

	case http.MethodPost:
		var body struct {
			Command string `json:"command"`
		}
		if !decodeAdminJSON(w, r, &body) {
			return
		}
		trimmed := strings.Trim(body.Command, "\r\n")
		if strings.ContainsAny(trimmed, "\r\n") {
			httpapi.Error(w, http.StatusBadRequest, "invalid_command", "command must be a single line")
			return
		}
		cmd := strings.TrimSpace(trimmed)
		if cmd == "" {
			httpapi.Error(w, http.StatusBadRequest, "invalid_command", "command must not be empty")
			return
		}
		if (strings.EqualFold(cmd, "start") || strings.EqualFold(cmd, "/start")) && !st.Running {
			if err := prov.MinecraftStartServer(); err != nil {
				httpapi.Error(w, http.StatusConflict, "start_failed", err.Error())
				return
			}
			httpapi.Write(w, http.StatusOK, map[string]any{
				"ok":      true,
				"command": cmd,
				"action":  "started",
			})
			return
		}
		if err := prov.MinecraftSendCommand(cmd); err != nil {
			if errors.Is(err, mcserver.ErrNotRunning) {
				httpapi.Error(w, http.StatusConflict, "not_running", err.Error())
				return
			}
			httpapi.Error(w, http.StatusBadRequest, "invalid_command", err.Error())
			return
		}
		httpapi.Write(w, http.StatusOK, map[string]any{
			"ok":      true,
			"command": cmd,
		})

	default:
		adminMethodNotAllowed(w, "GET, HEAD, POST")
	}
}

func handleAdminHealth(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		adminMethodNotAllowed(w, "GET, HEAD")
		return
	}
	snap := ctrl.Snapshot()
	intelSt := ctrl.IntelStatus()
	remoteSt := ctrl.RemoteRulesStatus()
	resp := map[string]any{
		"status":            "ok",
		"sites_count":       len(snap.Sites),
		"ssh_enabled":       snap.SSHEnabled(),
		"minecraft_enabled": snap.MinecraftEnabled(),
		"tls_source":        ctrl.TLSSource(),
		"threat_entries":    intelSt.ThreatEntries,
		"ai_entries":        intelSt.AIEntries,
		"vpn_entries":       intelSt.VPNEntries,
		"remote_rules":      remoteSt.TotalRules,
	}
	if prov, ok := ctrl.(MinecraftServerStatusProvider); ok {
		if mcSt := prov.MinecraftServerStatus(); mcSt != nil {
			resp["minecraft_server"] = mcSt
		}
	}
	httpapi.Write(w, http.StatusOK, resp)
}

func handleAdminTLSStatus(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		adminMethodNotAllowed(w, "GET, HEAD")
		return
	}
	httpapi.Write(w, http.StatusOK, ctrl.TLSStatus())
}

func handleAdminTLSRenew(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodPost {
		adminMethodNotAllowed(w, "POST")
		return
	}
	status, err := ctrl.RenewTLS(r.Context())
	if err != nil {
		if tlsmanager.IsCertificateError(err) {
			httpapi.Error(w, http.StatusUnprocessableEntity, "certificate_error", err.Error())
			return
		}
		httpapi.Error(w, http.StatusInternalServerError, "renewal_error", err.Error())
		return
	}
	httpapi.Write(w, http.StatusOK, status)
}

func handleAdminIntelStatus(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		adminMethodNotAllowed(w, "GET, HEAD")
		return
	}
	httpapi.Write(w, http.StatusOK, ctrl.IntelStatus())
}

func handleAdminIntelRefresh(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodPost {
		adminMethodNotAllowed(w, "POST")
		return
	}
	httpapi.Write(w, http.StatusOK, ctrl.RefreshIntel(r.Context()))
}

func handleAdminRemoteRulesStatus(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		adminMethodNotAllowed(w, "GET, HEAD")
		return
	}
	httpapi.Write(w, http.StatusOK, ctrl.RemoteRulesStatus())
}

func handleAdminRemoteRulesRefresh(w http.ResponseWriter, r *http.Request, ctrl ConfigController) {
	if r.Method != http.MethodPost {
		adminMethodNotAllowed(w, "POST")
		return
	}
	httpapi.Write(w, http.StatusOK, ctrl.RefreshRemoteRules(r.Context()))
}

func handleAdminConfig(w http.ResponseWriter, r *http.Request, ctrl configEditor) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		httpapi.Write(w, http.StatusOK, ctrl.Snapshot().Redacted())
	case http.MethodPut:
		next := config.Default()
		next.Sites = nil
		if !decodeAdminJSON(w, r, &next) {
			return
		}
		cur := ctrl.Snapshot()
		next.Defaults.RestoreVerificationSecret(cur.Defaults)
		for i := range next.Sites {
			site := &next.Sites[i]
			if site.WAF.Verification.SecretKey == config.RedactedValue {
				if idx := findSiteIndex(cur, host.Normalize(site.Domain)); idx >= 0 {
					site.WAF.RestoreVerificationSecret(cur.Sites[idx].WAF)
				}
			}
		}
		if next.Secret == "" || next.Secret == config.RedactedValue {
			next.Secret = cur.Secret
		}
		if next.AdminToken == "" || next.AdminToken == config.RedactedValue {
			next.AdminToken = cur.AdminToken
		}
		if next.TLS.KeyPassword == "" || next.TLS.KeyPassword == config.RedactedValue {
			next.TLS.KeyPassword = cur.TLS.KeyPassword
		}
		if next.TLS.EABHMACKey == "" || next.TLS.EABHMACKey == config.RedactedValue {
			next.TLS.EABHMACKey = cur.TLS.EABHMACKey
		}
		if config.IsRedactedURL(next.RedisURL) {
			// Keep the rest of the submitted URL (host, database, ...) and put the current password back.
			restored, err := config.RestoreRedactedURLPassword(next.RedisURL, cur.RedisURL)
			if err != nil {
				httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
				return
			}
			next.RedisURL = restored
		}
		if err := ctrl.ReplaceConfig(next); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		httpapi.Write(w, http.StatusOK, ctrl.Snapshot().Redacted())
	default:
		adminMethodNotAllowed(w, "GET, HEAD, PUT")
	}
}

func handleAdminSitesCollection(w http.ResponseWriter, r *http.Request, ctrl configEditor) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		snap := ctrl.Snapshot().Redacted()
		if snap.Sites == nil {
			snap.Sites = []config.SiteConfig{}
		}
		httpapi.Write(w, http.StatusOK, map[string]any{
			"items": snap.Sites,
			"total": len(snap.Sites),
		})
	case http.MethodPost:
		snap := ctrl.Snapshot()
		site := config.SiteConfig{
			Protect: true,
			WAF:     snap.Defaults.SiteDefaults(),
		}
		if !decodeAdminJSON(w, r, &site) {
			return
		}
		if err := site.Validate(); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		for _, existing := range snap.Sites {
			if existing.Domain == site.Domain {
				httpapi.Error(w, http.StatusConflict, "site_exists", "site already exists: "+site.Domain)
				return
			}
		}
		snap.Sites = append(slices.Clone(snap.Sites), site)
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		w.Header().Set("Location", "/api/v1/sites/"+url.PathEscape(site.Domain))
		httpapi.Write(w, http.StatusCreated, site.Redacted())
	default:
		adminMethodNotAllowed(w, "GET, HEAD, POST")
	}
}

func findSiteIndex(snap config.Config, domain string) int {
	for i, s := range snap.Sites {
		if s.Domain == domain {
			return i
		}
	}
	return -1
}

// apply builds an independent candidate so normalization and validation cannot
// mutate the live site's nested configuration when an update fails.
func (patch SitePatchPayload) apply(site config.SiteConfig) config.SiteConfig {
	target := site.Clone()
	if patch.Upstreams != nil {
		target.Upstreams = append([]string(nil), (*patch.Upstreams)...)
	}
	if patch.Routes != nil {
		cloned := make([]config.RouteConfig, len(*patch.Routes))
		for i, rc := range *patch.Routes {
			cloned[i] = rc.Clone()
		}
		target.Routes = cloned
	}
	if patch.Headers != nil {
		cloned := make(map[string]string, len(*patch.Headers))
		for k, v := range *patch.Headers {
			cloned[k] = v
		}
		target.Headers = cloned
	}
	if patch.ClearAuth {
		target.Auth = nil
	} else if patch.Auth != nil {
		target.Auth = patch.Auth.Clone()
	}
	if patch.Protect != nil {
		target.Protect = *patch.Protect
	}
	if patch.VerifyLevel != nil {
		target.WAF.VerifyLevel = *patch.VerifyLevel
	}
	if patch.Verification != nil || patch.VerifyMethod != nil {
		target.WAF.Verification = config.VerificationConfig{}
		if patch.Verification != nil {
			target.WAF.Verification = *patch.Verification
		}
		if patch.VerifyMethod != nil {
			target.WAF.VerifyMethod = *patch.VerifyMethod
		}
		target.WAF.RestoreVerificationSecret(site.WAF)
	}
	if patch.Difficulty != nil {
		target.WAF.Difficulty = *patch.Difficulty
	}
	if patch.RateLimit != nil {
		target.WAF.RateLimit = *patch.RateLimit
	}
	if patch.RateWindow != nil {
		target.WAF.RateWindow = *patch.RateWindow
	}
	if patch.ChallengeTTL != nil {
		target.WAF.ChallengeTTL = *patch.ChallengeTTL
	}
	if patch.ClearanceTTL != nil {
		target.WAF.ClearanceTTL = *patch.ClearanceTTL
	}
	if patch.CookieName != nil {
		target.WAF.CookieName = *patch.CookieName
	}
	if patch.CookieSecure != nil {
		target.WAF.CookieSecure = *patch.CookieSecure
	}
	if patch.DefaultRules != nil {
		v := *patch.DefaultRules
		target.WAF.DefaultRules = &v
	}
	if patch.Rules != nil {
		cloned := make([]config.CustomRule, len(*patch.Rules))
		for i, cr := range *patch.Rules {
			cloned[i] = cr.Clone()
		}
		target.WAF.Rules = cloned
	}
	if patch.RemoteRules != nil {
		target.WAF.RemoteRules = append([]string(nil), (*patch.RemoteRules)...)
	}
	if patch.RuleSources != nil {
		target.WAF.RuleSources = append([]config.RuleSource(nil), (*patch.RuleSources)...)
	}
	if patch.CertFile != nil {
		target.CertFile = *patch.CertFile
	}
	if patch.KeyFile != nil {
		target.KeyFile = *patch.KeyFile
	}
	if patch.ClearMascot {
		target.Mascot = nil
	} else if patch.Mascot != nil {
		target.Mascot = patch.Mascot.Clone()
	}
	return target
}

func handleAdminSiteItem(w http.ResponseWriter, r *http.Request, ctrl configEditor, domain string) {
	snap := ctrl.Snapshot()
	idx := findSiteIndex(snap, domain)
	if idx == -1 {
		httpapi.Error(w, http.StatusNotFound, "not_found", "site not found: "+domain)
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		httpapi.Write(w, http.StatusOK, snap.Sites[idx].Redacted())

	case http.MethodPut:
		updated := config.SiteConfig{
			Domain:  domain,
			Protect: true,
			WAF:     snap.Defaults.SiteDefaults(),
		}
		if !decodeAdminJSON(w, r, &updated) {
			return
		}
		updated.Domain = domain
		updated.WAF.RestoreVerificationSecret(snap.Sites[idx].WAF)
		if err := updated.Validate(); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		sites := slices.Clone(snap.Sites)
		sites[idx] = updated
		snap.Sites = sites
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		httpapi.Write(w, http.StatusOK, updated.Redacted())

	case http.MethodPatch:
		var patch SitePatchPayload
		if !decodeAdminJSON(w, r, &patch) {
			return
		}
		target := patch.apply(snap.Sites[idx])
		if err := target.Validate(); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		sites := slices.Clone(snap.Sites)
		sites[idx] = target
		snap.Sites = sites
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		httpapi.Write(w, http.StatusOK, target.Redacted())

	case http.MethodDelete:
		if len(snap.Sites) <= 1 && !snap.SSHEnabled() && !snap.MinecraftEnabled() {
			httpapi.Error(w, http.StatusConflict, "last_site", "cannot delete the last configured site")
			return
		}
		sites := slices.Delete(slices.Clone(snap.Sites), idx, idx+1)
		snap.Sites = sites
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)

	default:
		adminMethodNotAllowed(w, "GET, HEAD, PUT, PATCH, DELETE")
	}
}

func handleAdminSiteRulesCollection(w http.ResponseWriter, r *http.Request, ctrl configEditor, domain string) {
	snap := ctrl.Snapshot()
	idx := findSiteIndex(snap, domain)
	if idx == -1 {
		httpapi.Error(w, http.StatusNotFound, "not_found", "site not found: "+domain)
		return
	}

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		rules := snap.Sites[idx].WAF.Rules
		if rules == nil {
			rules = []config.CustomRule{}
		}
		httpapi.Write(w, http.StatusOK, map[string]any{
			"items": rules,
			"total": len(rules),
		})

	case http.MethodPost:
		var rule config.CustomRule
		if !decodeAdminJSON(w, r, &rule) {
			return
		}
		if err := rule.Validate(); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		sites := slices.Clone(snap.Sites)
		target := sites[idx]
		target.WAF.Rules = append(slices.Clone(target.WAF.Rules), rule)
		sites[idx] = target
		snap.Sites = sites
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		ruleIdx := len(target.WAF.Rules) - 1
		w.Header().Set("Location", "/api/v1/sites/"+url.PathEscape(domain)+"/rules/"+strconv.Itoa(ruleIdx))
		httpapi.Write(w, http.StatusCreated, rule)

	case http.MethodPut:
		var rules []config.CustomRule
		if !decodeAdminJSON(w, r, &rules) {
			return
		}
		for i := range rules {
			if err := rules[i].Validate(); err != nil {
				httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
				return
			}
		}
		sites := slices.Clone(snap.Sites)
		target := sites[idx]
		target.WAF.Rules = rules
		sites[idx] = target
		snap.Sites = sites
		if err := ctrl.ReplaceConfig(snap); err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		httpapi.Write(w, http.StatusOK, map[string]any{
			"items": rules,
			"total": len(rules),
		})

	default:
		adminMethodNotAllowed(w, "GET, HEAD, POST, PUT")
	}
}

func handleAdminSiteRuleItem(w http.ResponseWriter, r *http.Request, ctrl configEditor, domain, idOrName string) {
	if r.Method != http.MethodDelete && r.Method != http.MethodGet && r.Method != http.MethodHead {
		adminMethodNotAllowed(w, "GET, HEAD, DELETE")
		return
	}
	snap := ctrl.Snapshot()
	idx := findSiteIndex(snap, domain)
	if idx == -1 {
		httpapi.Error(w, http.StatusNotFound, "not_found", "site not found: "+domain)
		return
	}
	rules := snap.Sites[idx].WAF.Rules
	ruleIdx := -1
	if parsedIdx, err := strconv.Atoi(idOrName); err == nil && parsedIdx >= 0 && parsedIdx < len(rules) {
		ruleIdx = parsedIdx
	} else {
		for i, cr := range rules {
			if cr.Name != "" && cr.Name == idOrName {
				ruleIdx = i
				break
			}
		}
	}
	if ruleIdx == -1 {
		httpapi.Error(w, http.StatusNotFound, "not_found", "rule not found: "+idOrName)
		return
	}
	if r.Method != http.MethodDelete {
		httpapi.Write(w, http.StatusOK, rules[ruleIdx])
		return
	}
	rules = slices.Delete(slices.Clone(rules), ruleIdx, ruleIdx+1)
	sites := slices.Clone(snap.Sites)
	target := sites[idx]
	target.WAF.Rules = rules
	sites[idx] = target
	snap.Sites = sites
	if err := ctrl.ReplaceConfig(snap); err != nil {
		httpapi.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func adminMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	httpapi.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "allowed methods: "+allow)
}

func decodeAdminJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !httpapi.IsJSON(r.Header) {
		httpapi.Error(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	status, err := httpapi.Decode(r.Body, 1<<20, dst)
	if err == nil {
		return true
	}
	if status == http.StatusRequestEntityTooLarge {
		httpapi.Error(w, status, "payload_too_large", err.Error())
	} else {
		httpapi.Error(w, http.StatusBadRequest, "bad_request", err.Error())
	}
	return false
}
