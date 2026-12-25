package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gymbag/internal/config"
	"gymbag/internal/tlsmanager"
)

func apiCall(t *testing.T, h http.Handler, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "Application/JSON; charset=utf-8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s = %d, want %d with no-store: %.200s", method, path, rec.Code, want, rec.Body.String())
	}
	if want == 204 {
		if rec.Body.Len() != 0 {
			t.Fatalf("unexpected response body on DELETE: %s", rec.Body.String())
		}
		return rec
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("invalid JSON response for %s %s: %s", method, path, rec.Body.String())
	}
	if want >= 400 {
		var problem struct {
			OK    *bool
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil || problem.OK == nil || *problem.OK || problem.Error.Code == "" || problem.Error.Message == "" {
			t.Fatalf("invalid error response: %s", rec.Body.String())
		}
	}
	return rec
}

func TestAdminSiteAndRuleLifecycle(t *testing.T) {
	ctrl := &recordingConfigController{mockConsoleController: newMockConsoleController(), cur: config.Default()}
	ctrl.cur.Sites = nil
	h := NewAdminHandler(ctrl)
	const sites = "/api/v1/sites"
	const site = sites + "/app.test"
	const rules = site + "/rules"
	const create = `{"domain":"APP.test","upstreams":["http://one:80"]}`
	if rec := apiCall(t, h, "GET", sites, "", 200); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatal(rec.Body.String())
	}
	if rec := apiCall(t, h, "POST", sites, create, 201); rec.Header().Get("Location") != site {
		t.Fatal(rec.Header())
	}
	apiCall(t, h, "POST", sites, create, 409)
	apiCall(t, h, "DELETE", site, "", 409)
	apiCall(t, h, "PUT", site, `{"upstreams":["http://two:80"]}`, 200)
	apiCall(t, h, "PATCH", site, `{"upstreams":["http://three:80"],"headers":{"X-Test":"edge"},"protect":false,
		"verify_level":1,"difficulty":2,"rate_limit":20,"rate_window":15,"challenge_ttl":60,"clearance_ttl":300,
		"cookie_name":"auth","cookie_secure":false,"default_rules":false,"remote_rules":[],"rule_sources":[],
		"routes":[{"path":"/hi","respond":{"body":"ok","status":200}}],"auth":{"url":"https://auth.test"},
		"cert_file":"cert.pem","key_file":"key.pem","rules":[{"action":"block","paths":["/a"]}]}`, 200)
	got := ctrl.cur.Sites[0]
	if got.Domain != "app.test" || got.Protect || got.PrimaryUpstream() != "http://three:80" || got.Headers["X-Test"] != "edge" || got.Auth == nil || got.WAF.RateLimit != 20 || len(got.Routes) != 1 || len(got.WAF.Rules) != 1 {
		t.Fatalf("unexpected site after patch: %+v", got)
	}
	apiCall(t, h, "PATCH", site, `{"clear_auth":true,"clear_mascot":true,"rules":[]}`, 200)
	if ctrl.cur.Sites[0].Auth != nil || len(ctrl.cur.Sites[0].WAF.Rules) != 0 {
		t.Fatal("clear operations did not apply")
	}
	const rule = `{"name":"deny","action":"block","methods":["post"]}`
	rec := apiCall(t, h, "POST", rules, rule, 201)
	if rec.Header().Get("Location") != rules+"/0" {
		t.Fatal(rec.Header())
	}
	for _, path := range []string{rec.Header().Get("Location"), rules + "/deny"} {
		if item := apiCall(t, h, "GET", path, "", 200); item.Body.String() != rec.Body.String() {
			t.Fatalf("GET %s = %s", path, item.Body.String())
		}
	}
	apiCall(t, h, "PUT", rules, "["+rule+","+rule+"]", 200)
	apiCall(t, h, "PUT", rules, `[{"action":"block"}]`, 422)
	apiCall(t, h, "PUT", rules, "null", 400)
	if len(ctrl.cur.Sites[0].WAF.Rules) != 2 {
		t.Fatal("invalid PUT changed rules")
	}
	apiCall(t, h, "DELETE", rules+"/1", "", 204)
	apiCall(t, h, "DELETE", rules+"/deny", "", 204)
	apiCall(t, h, "GET", rules+"/0", "", 404)
	if rec := apiCall(t, h, "GET", rules, "", 200); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatal(rec.Body.String())
	}
}

func TestAdminMethodAndPathContract(t *testing.T) {
	ctrl := &recordingConfigController{mockConsoleController: newMockConsoleController(), cur: config.Default()}
	ctrl.cur.Sites = []config.SiteConfig{{Domain: "app.test"}}
	h := NewAdminHandler(ctrl)
	for path, allow := range map[string]string{
		"health": "GET, HEAD", "config": "GET, HEAD, PUT", "tls": "GET, HEAD", "tls/renew": "POST", "intel": "GET, HEAD", "intel/refresh": "POST",
		"rules/remote": "GET, HEAD", "rules/remote/refresh": "POST", "minecraft/console": "GET, HEAD, POST", "sites": "GET, HEAD, POST",
		"sites/app.test": "GET, HEAD, PUT, PATCH, DELETE", "sites/app.test/rules": "GET, HEAD, POST, PUT", "sites/app.test/rules/0": "GET, HEAD, DELETE",
	} {
		rec := apiCall(t, h, "TRACE", "/api/v1/"+path, "", 405)
		if rec.Header().Get("Allow") != allow {
			t.Errorf("%s Allow = %q", path, rec.Header().Get("Allow"))
		}
	}
	for _, path := range []string{"/", "/api/v1/unknown", "/api/v1/sites//", "/api/v1/sites/app.test%2Frules", "/api/v1/sites/missing", "/api/v1/sites/app.test/wrong", "/api/v1/sites/missing/rules", "/api/v1/sites/missing/rules/0"} {
		apiCall(t, h, "GET", path, "", 404)
	}
	for _, path := range []string{"health", "config", "tls", "intel", "rules/remote", "sites", "sites/app.test", "sites/app.test/rules", "minecraft/console"} {
		apiCall(t, h, "GET", "/api/v1/"+path, "", 200)
	}
	apiCall(t, h, "POST", "/api/v1/rules/remote/refresh", "", 200)
	server := httptest.NewServer(h)
	defer server.Close()
	for _, path := range []string{"config", "sites", "sites/app.test", "sites/app.test/rules", "minecraft/console?stream=1"} {
		resp, err := server.Client().Head(server.URL + "/api/v1/" + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("HEAD %s = %d", path, resp.StatusCode)
		}
	}
}

func TestAdminRejectsAmbiguousWrites(t *testing.T) {
	ctrl := newMockConsoleController()
	h := NewAdminHandler(ctrl)
	const path = "/api/v1/minecraft/console"
	const command = `{"command":"list"}`
	for _, body := range []string{"", "null", command + command, command + " trailing", `{"command":"list","extra":1}`} {
		apiCall(t, h, "POST", path, body, 400)
	}
	limit := command + strings.Repeat(" ", (1<<20)-len(command))
	apiCall(t, h, "POST", path, limit+"x", 413)
	for _, ct := range []string{"", "text/plain", "application/jsonp", "application/json;bad"} {
		req := httptest.NewRequest("POST", path, strings.NewReader(command))
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 415 {
			t.Errorf("Content-Type %q = %d", ct, rec.Code)
		}
	}
	if len(ctrl.sentCommands) != 0 {
		t.Fatalf("invalid body executed: %v", ctrl.sentCommands)
	}
	apiCall(t, h, "POST", path, limit, 200)
	if len(ctrl.sentCommands) != 1 || ctrl.sentCommands[0] != "list" {
		t.Fatal(ctrl.sentCommands)
	}
}

func TestAdminRejectsAmbiguousCredentialsAndOrigins(t *testing.T) {
	h := AdminHostGuard("localhost:2019", AdminTokenAuth(func() string { return "token" }, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("request reached admin") })))
	for _, tc := range []struct {
		key, value string
		want       int
	}{
		{"Origin", "https://elsewhere.test", 403}, {"Authorization", "Bearer another", 401},
		{"Origin", "http://user@localhost:2019", 403}, {"Origin", "http://localhost:2019/path", 403},
	} {
		req := httptest.NewRequest("GET", "http://localhost:2019/api/v1/config", nil)
		req.Header.Set("Authorization", "Bearer token")
		if strings.HasPrefix(tc.value, "https:") {
			req.Header.Set("Origin", "http://localhost:2019")
		}
		req.Header.Add(tc.key, tc.value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s = %d, %v", tc.value, rec.Code, rec.Header())
		}
	}
}

func TestWAFResourceResponses(t *testing.T) {
	h := newHardeningRuntime(t, func(c *config.Config) {
		open := protectedSite("open.test")
		open.Protect = false
		c.Sites = []config.SiteConfig{protectedSite("app.test"), open}
	})
	api := h.rt.HTTPSHandler
	// On protected sites unknown paths first go through the normal challenge policy.
	apiCall(t, api, "GET", "https://open.test/.waf/v1/unknown", "", 404)
	const base = "https://app.test/.waf/v1/"
	const proof = `{"challenge_id":"missing","nonce":0,"verified":true}`
	for _, tc := range []struct {
		method, path, body, allow string
		status                    int
	}{
		{"GET", "challenges", "", "", 200}, {"PUT", "challenges", "", "GET, POST", 405}, {"PUT", "session", "", "GET, HEAD, DELETE", 405},
		{"GET", "verifications", "", "POST, OPTIONS", 405}, {"POST", "verifications", proof, "", 403},
		{"POST", "verifications", proof + proof, "", 400}, {"POST", "verifications", proof + strings.Repeat(" ", 8192), "", 413},
		{"POST", "verifications", `{"challenge_id":"id","nonce":"0","verified":true}`, "", 422},
		{"POST", "verifications", `{"challenge_id":"id","verified":true}`, "", 422},
		{"POST", "verifications", `{"challenge_id":"id","nonce":-1,"verified":true}`, "", 422},
		{"POST", "challenges", "", "", 201}, {"GET", "session", "", "", 200}, {"DELETE", "session", "", "", 204},
	} {
		rec := apiCall(t, api, tc.method, base+tc.path, tc.body, tc.status)
		if rec.Header().Get("Allow") != tc.allow {
			t.Errorf("%s Allow = %s", tc.path, rec.Header().Get("Allow"))
		}
		if tc.status == 201 && (!strings.Contains(rec.Body.String(), "challenge_id") || rec.Header().Get("Location") != "") {
			t.Fatal("challenge should be in response body")
		}
	}
}

// Reject otherwise valid edits to exercise failures after validation.
type rejectingAdmin struct {
	*recordingConfigController
	renewErr error
}

func (a *rejectingAdmin) ReplaceConfig(config.Config) error           { return errors.New("reload failed") }
func (a *rejectingAdmin) RenewTLS(context.Context) (TLSStatus, error) { return TLSStatus{}, a.renewErr }

func TestAdminRejectedChanges(t *testing.T) {
	cfg := config.Default()
	cfg.Sites = []config.SiteConfig{protectedSite("app.test"), protectedSite("other.test")}
	cfg.Sites[0].WAF.Rules = []config.CustomRule{{Name: "original", Action: "block", Paths: []string{"/a"}}}
	ctrl := &rejectingAdmin{recordingConfigController: &recordingConfigController{mockConsoleController: newMockConsoleController(), cur: cfg}}
	h := NewAdminHandler(ctrl)
	before, _ := json.Marshal(ctrl.cur)
	const sites = "/api/v1/sites"
	const site = sites + "/app.test"
	const rules = site + "/rules"
	const rule = `{"action":"allow","paths":["/public"]}`
	for _, tc := range []struct{ method, path, body string }{
		{"PUT", "/api/v1/config", "{}"}, {"POST", sites, `{"domain":"new.test","upstreams":[":3000"]}`},
		{"PUT", site, `{"upstreams":[":3000"]}`}, {"PATCH", site, `{"mascot":"https://cdn.test/icon.png"}`}, {"DELETE", site, ""},
		{"POST", rules, rule}, {"PUT", rules, "[]"}, {"DELETE", rules + "/original", ""},
	} {
		rec := apiCall(t, h, tc.method, tc.path, tc.body, 422)
		after, _ := json.Marshal(ctrl.cur)
		if !strings.Contains(rec.Body.String(), "reload failed") || string(after) != string(before) {
			t.Fatalf("%s %s: %s, changed=%v", tc.method, tc.path, rec.Body.String(), string(after) != string(before))
		}
		if tc.method != "DELETE" {
			apiCall(t, h, tc.method, tc.path, "{", 400)
		}
	}
	for _, path := range []string{sites, rules} {
		apiCall(t, h, "POST", path, "{}", 422)
	}
	apiCall(t, h, "PUT", site, "{}", 422)
	apiCall(t, h, "PATCH", site, `{"difficulty":99}`, 422)
	ctrl.renewErr = &tlsmanager.CertificateError{Msg: "bad certificate"}
	apiCall(t, h, "POST", "/api/v1/tls/renew", "", 422)
	ctrl.renewErr = errors.New("internal failure")
	apiCall(t, h, "POST", "/api/v1/tls/renew", "", 500)
	ctrl.hasServer = false
	apiCall(t, h, "GET", "/api/v1/minecraft/console", "", 404)
	apiCall(t, h, "GET", "/api/v1/sites/%20", "", 404)
}

func TestAdminConsolePagination(t *testing.T) {
	ctrl := newMockConsoleController()
	h := NewAdminHandler(ctrl)
	const path = "/api/v1/minecraft/console"
	for _, query := range []string{"?since=-1", "?limit=-1", "?limit=bad"} {
		apiCall(t, h, "GET", path+query, "", 400)
	}
	for _, body := range []string{`{"command":"  "}`, `{"command":"list\nstop"}`} {
		apiCall(t, h, "POST", path, body, 400)
	}
	for range 1002 {
		ctrl.pushLine("stdout", "hello")
	}
	for _, tc := range []struct {
		query        string
		first, total int
	}{{"?limit=5000", 3, 1000}, {"?limit=0", 0, 0}, {"?since=1000", 1001, 2}} {
		rec := apiCall(t, h, "GET", path+tc.query, "", 200)
		var got struct{ Lines []struct{ Seq int } }
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Lines == nil || len(got.Lines) != tc.total || (tc.total > 0 && got.Lines[0].Seq != tc.first) {
			t.Fatalf("%s: %d lines, err %v", tc.query, len(got.Lines), err)
		}
	}
}
