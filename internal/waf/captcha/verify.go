// Package captcha verifies single-use browser tokens with their issuing providers.
package captcha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"gymbag/internal/config"
	"gymbag/internal/host"
)

const MaxTokenSize = 16 << 10

var (
	turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
)

// Verifier shares a bounded HTTP client across sites and config reloads.
type Verifier struct{ client *http.Client }

func NewVerifier() *Verifier {
	return &Verifier{client: &http.Client{
		Timeout: 5 * time.Second,
		// Never forward a private key or token to a redirect target.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

var errUnavailable = errors.New("CAPTCHA verification unavailable")

// Verify distinguishes rejected tokens from provider failures. Neither
// response bodies nor transport errors containing credentials reach callers.
func (v *Verifier) Verify(ctx context.Context, cfg config.VerificationConfig, hostname, ip, token string) (bool, error) {
	if strings.TrimSpace(token) == "" || len(token) > MaxTokenSize || hostname == "" {
		return false, nil
	}
	secret := cfg.Secret()
	if strings.TrimSpace(secret) == "" {
		return false, errUnavailable
	}
	var endpoint string
	switch cfg.Method {
	case "turnstile":
		endpoint = turnstileVerifyURL
	case "recaptcha_v2", "recaptcha_v3":
		endpoint = "https://www.google.com/recaptcha/api/siteverify"
	case "hcaptcha":
		endpoint = "https://api.hcaptcha.com/siteverify"
	case "friendly_captcha":
		endpoint = "https://global.frcapi.com/api/v2/captcha/siteverify"
	case "arkose":
		endpoint = "https://verify-api.arkoselabs.com/api/v4/verify/"
		if cfg.ArkoseCompany != "" {
			endpoint = "https://" + cfg.ArkoseCompany + "-verify.arkoselabs.com/api/v4/verify/"
		}
	default:
		return false, errUnavailable
	}

	var body io.Reader
	contentType := "application/x-www-form-urlencoded"
	if cfg.Method == "arkose" || cfg.Method == "friendly_captcha" {
		fields := map[string]string{"private_key": secret, "session_token": token}
		if cfg.Method == "friendly_captcha" {
			fields = map[string]string{"sitekey": cfg.SiteKey, "response": token}
		}
		payload, _ := json.Marshal(fields)
		body = bytes.NewReader(payload)
		contentType = "application/json"
	} else {
		form := url.Values{"response": {token}, "secret": {secret}, "remoteip": {ip}}
		if cfg.Method == "hcaptcha" {
			form.Set("sitekey", cfg.SiteKey)
		}
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return false, errUnavailable
	}
	req.Header.Set("Content-Type", contentType)
	if cfg.Method == "friendly_captcha" {
		req.Header.Set("X-API-Key", secret)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return false, errUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, errUnavailable
	}
	const limit = 128 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return false, errUnavailable
	}
	if cfg.Method == "arkose" {
		return verifyArkose(raw, ip)
	}
	var result struct {
		Success  bool     `json:"success"`
		Hostname string   `json:"hostname"`
		Action   string   `json:"action"`
		Score    *float64 `json:"score"`
		Data     struct {
			Challenge struct {
				Origin string `json:"origin"`
			} `json:"challenge"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return false, errUnavailable
	}
	if !result.Success {
		return false, nil
	}
	if cfg.Method == "friendly_captcha" {
		// Friendly binds the sitekey in the request. Origin can be unavailable.
		origin := result.Data.Challenge.Origin
		if origin == "" {
			return true, nil
		}
		u, err := url.Parse(origin)
		return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && host.Normalize(u.Hostname()) == hostname, nil
	}
	if host.Normalize(result.Hostname) != hostname {
		return false, nil
	}
	if cfg.Method == "recaptcha_v3" {
		return result.Action == cfg.Action && result.Score != nil && cfg.MinScore != nil && *result.Score >= *cfg.MinScore && *result.Score <= 1, nil
	}
	return true, nil
}

func verifyArkose(raw []byte, ip string) (bool, error) {
	var result struct {
		Session struct {
			Solved  bool  `json:"solved"`
			Legit   bool  `json:"session_is_legit"`
			Used    *bool `json:"previously_verified"`
			Expired bool  `json:"session_timed_out"`
		} `json:"session_details"`
		IP struct {
			UserIP string `json:"user_ip"`
		} `json:"ip_intelligence"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return false, errUnavailable
	}
	s := result.Session
	if !s.Solved || !s.Legit || s.Used == nil || *s.Used || s.Expired {
		return false, nil
	}
	if addr := result.IP.UserIP; addr != "" {
		parsed := net.ParseIP(addr)
		return parsed != nil && parsed.Equal(net.ParseIP(ip)), nil
	}
	return true, nil
}
