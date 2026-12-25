package tcpguard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"gymbag/internal/store"
	"gymbag/internal/tlsmanager"
	"gymbag/internal/waf"
)

type portalProof struct {
	issued, verified int
}

func (p *portalProof) Issue(context.Context, string, string, int, int) (string, int, error) {
	p.issued++
	return "proof", 1, nil
}

func (p *portalProof) Verify(context.Context, string, string, waf.Submission) (bool, error) {
	p.verified++
	return true, nil
}

func TestPortalReadRoutes(t *testing.T) {
	board := tlsmanager.NewHTTP01Board()
	board.Publish("token", "authorization")
	mem := store.NewMemoryStore()
	if err := mem.SaveGateTicket(t.Context(), "ticket", store.GateTicket{Service: "ssh"}, 60); err != nil {
		t.Fatal(err)
	}
	proof := &portalProof{}
	portal := NewVerifyPortal(mem, proof, board, nil)
	const acme = "/.well-known/acme-challenge/"
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", 200}, {"POST", "/", 405}, {"DELETE", acme + "token", 405}, {"GET", acme + "missing", 404},
		{"GET", acme + "token", 200}, {"HEAD", acme + "token", 200}, {"GET", acme + "token/sub", 404},
		{"GET", "/other/v/ticket", 404}, {"GET", "/v//ticket", 404}, {"GET", "/v/expired", 410},
		{"POST", "/verify/ticket", 405}, {"HEAD", "/v/ticket", 200}, {"PUT", "/.waf/assets/file", 405},
	} {
		rec := httptest.NewRecorder()
		portal.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status || (tc.status == 405 && rec.Header().Get("Allow") != "GET, HEAD") || (tc.method == "HEAD" && rec.Body.Len() != 0) {
			t.Errorf("%s %s = %d, headers %v", tc.method, tc.path, rec.Code, rec.Header())
		}
		if tc.method == "GET" && tc.path == acme+"token" && rec.Body.String() != "authorization" {
			t.Fatal("wrong ACME response")
		}
	}
	if proof.issued != 0 {
		t.Fatalf("unexpected challenges issued: %d", proof.issued)
	}
}

type lostTicket struct {
	store.GateStore
	err error
}

func (s lostTicket) ConsumeGateTicket(context.Context, string) (bool, error) { return false, s.err }

func TestPortalRejectsInvalidOrConsumedTickets(t *testing.T) {
	mem := store.NewMemoryStore()
	ticket := store.GateTicket{Service: "ssh", ClientIP: "192.0.2.8"}
	if err := mem.SaveGateTicket(t.Context(), "ticket", ticket, 60); err != nil {
		t.Fatal(err)
	}
	proof := &portalProof{}
	const payload = `{"token":"ticket","challenge_id":"proof","nonce":0,"verified":true}`
	for _, tc := range []struct {
		method, content, body string
		want                  int
		failure               error
	}{
		{"GET", "", "", 405, nil}, {"POST", "application/jsonp", payload, 415, nil},
		{"POST", "application/json", payload + "{}", 400, nil}, {"POST", "application/json", payload + strings.Repeat(" ", 8192), 413, nil},
		{"POST", "application/json", `{"token":"ticket","challenge_id":"proof","verified":true}`, 422, nil},
		{"POST", "application/json", payload, 410, nil}, {"POST", "application/json", payload, 503, errors.New("unavailable")},
	} {
		p := NewVerifyPortal(lostTicket{mem, tc.failure}, proof, nil, nil)
		r := httptest.NewRequest(tc.method, "/.waf/gate/verify", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.content)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, r)
		var result struct {
			OK    *bool
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.OK == nil || *result.OK || result.Error.Code == "" || result.Error.Message == "" || rec.Code != tc.want {
			t.Errorf("wanted %d, got %d %s", tc.want, rec.Code, rec.Body.String())
		}
	}
	if proof.verified != 2 {
		t.Errorf("unexpected verification attempts: %d", proof.verified)
	}
	if _, ok, err := mem.IsCleared(t.Context(), ticket.Service, ticket.ClientIP); ok || err != nil {
		t.Fatalf("clearance after rejected ticket: %v, %v", ok, err)
	}
}

func TestPortalAssetCachingAndRouting(t *testing.T) {
	p := NewVerifyPortal(nil, nil, nil, nil)
	p.SetMascot(waf.MascotSources{}, waf.NewAssetStore())
	request := func(method, path, etag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, want %d", method, path, rec.Code, want)
		}
		return rec
	}
	asset := "/.waf/assets/" + waf.HappyAsset
	rec := request("GET", asset, "", 200)
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Body.Len() == 0 || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing asset or cache/security headers")
	}
	if request("HEAD", asset, "", 200).Body.Len() != 0 || request("GET", "/.waf/v1/assets/"+waf.HappyAsset, etag, 304).Body.Len() != 0 {
		t.Fatal("unexpected response body")
	}
	request("GET", "/.waf/assets/.env", "", 404)
	request("GET", "/verify/abc", "", 503)
	request("POST", "/.waf/gate/verify", "", 503)
	if rec := request("OPTIONS", "/.waf/gate/verify", "", 204); rec.Header().Get("Allow") != "POST, OPTIONS" {
		t.Fatal("missing Allow")
	}
	for path, want := range map[string]bool{"/v/id": true, "/verify/id": true, "/.waf/gate/verify": true, "/app/v/id": false, "/verify": false} {
		if IsGatePath(path) != want {
			t.Errorf("wrong shared-port route for %q", path)
		}
	}
}
