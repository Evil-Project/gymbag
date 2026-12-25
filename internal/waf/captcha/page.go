package captcha

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"html/template"
	"net/http"
	"net/url"

	"gymbag/internal/config"
)

// PublicChallenge is the allowlist for both the discovery API and the widget.
type PublicChallenge struct {
	Method        string `json:"method"`
	SiteKey       string `json:"site_key,omitempty"`
	Difficulty    int    `json:"difficulty,omitempty"`
	Action        string `json:"action,omitempty"`
	Appearance    string `json:"appearance,omitempty"`
	Theme         string `json:"theme,omitempty"`
	ArkoseCompany string `json:"arkose_company,omitempty"`
}

func Describe(v config.VerificationConfig, difficulty int) PublicChallenge {
	if v.Method == "pow" {
		return PublicChallenge{Method: "pow", Difficulty: difficulty}
	}
	return PublicChallenge{Method: v.Method, SiteKey: v.SiteKey, Action: v.Action, Appearance: v.Appearance, Theme: v.Theme, ArkoseCompany: v.ArkoseCompany}
}

//go:embed challenge.html
var challengeHTML string
var page = template.Must(template.New("captcha").Parse(challengeHTML))

type widget struct {
	PublicChallenge
	Nonce, Script string
}

func WriteChallenge(w http.ResponseWriter, v config.VerificationConfig) {
	data := widget{PublicChallenge: Describe(v, 0), Nonce: rand.Text()}
	var scripts, frames, connections string
	styles := "'unsafe-inline'"
	switch v.Method {
	case "turnstile":
		scripts = "https://challenges.cloudflare.com"
		frames = scripts
		data.Script = scripts + "/turnstile/v0/api.js?onload=widgetReady&render=explicit"
	case "recaptcha_v2", "recaptcha_v3":
		scripts = "https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/"
		frames = "https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/"
		connections = " https://www.google.com/recaptcha/"
		render := "explicit"
		if v.Method == "recaptcha_v3" {
			render = url.QueryEscape(v.SiteKey)
		}
		data.Script = "https://www.google.com/recaptcha/api.js?onload=widgetReady&render=" + render
	case "hcaptcha":
		scripts = "https://hcaptcha.com https://*.hcaptcha.com"
		frames = scripts
		connections = " " + scripts
		styles += " " + scripts
		data.Script = "https://js.hcaptcha.com/1/api.js?onload=widgetReady&render=explicit"
	case "friendly_captcha":
		data.Script = "https://cdn.jsdelivr.net/npm/@friendlycaptcha/sdk@1.1.5/site.min.js"
		scripts = data.Script
		frames = "https://*.frcapi.com"
	case "arkose":
		scripts = "https://*.arkoselabs.com"
		frames = scripts
		connections = " " + scripts
		company := v.ArkoseCompany
		if company == "" {
			company = "client"
		}
		data.Script = "https://" + company + "-api.arkoselabs.com/v2/" + url.PathEscape(v.SiteKey) + "/api.js"
	default:
		http.Error(w, "unsupported verification method", http.StatusInternalServerError)
		return
	}
	var body bytes.Buffer
	if err := page.Execute(&body, data); err != nil {
		http.Error(w, "unable to render challenge", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; style-src "+styles+
		"; script-src 'nonce-"+data.Nonce+"' "+scripts+"; frame-src "+frames+"; connect-src 'self'"+connections)
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write(body.Bytes())
}
