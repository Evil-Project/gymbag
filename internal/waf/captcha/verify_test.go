package captcha

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"gymbag/internal/config"
)

func TestVerifierTurnstileSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method %s", r.Method)
		}
		_ = r.ParseForm()
		if r.Form.Get("secret") != "sekret" || r.Form.Get("response") != "tok" {
			t.Fatalf("form %v", r.Form)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":  true,
			"hostname": "app.example.com",
		})
	}))
	t.Cleanup(srv.Close)

	v := NewVerifier()
	v.client = srv.Client()
	prev := turnstileVerifyURL
	turnstileVerifyURL = srv.URL
	t.Cleanup(func() { turnstileVerifyURL = prev })

	cfg := config.VerificationConfig{Method: "turnstile", SiteKey: "pub", SecretKey: "sekret"}
	ok, err := v.Verify(context.Background(), cfg, "app.example.com", "192.0.2.1", "tok")
	if err != nil || !ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
}

func TestVerifierRejectsHostnameMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "hostname": "evil.test"})
	}))
	t.Cleanup(srv.Close)

	v := NewVerifier()
	v.client = srv.Client()
	prev := turnstileVerifyURL
	turnstileVerifyURL = srv.URL
	t.Cleanup(func() { turnstileVerifyURL = prev })

	cfg := config.VerificationConfig{Method: "turnstile", SiteKey: "pub", SecretKey: "sekret"}
	ok, err := v.Verify(context.Background(), cfg, "app.example.com", "192.0.2.1", "tok")
	if err != nil || ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
}