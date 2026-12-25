package config

import (
	"errors"
	"math"
	"os"
	"regexp"
	"strings"
	"unicode"
)

// VerificationConfig selects how a website satisfies a WAF challenge.
// A site override replaces the complete provider, including its credentials.
type VerificationConfig struct {
	Method        string   `json:"method,omitempty"`
	SiteKey       string   `json:"site_key,omitempty"`
	SecretKey     string   `json:"secret_key,omitempty"`
	Action        string   `json:"action,omitempty"`
	MinScore      *float64 `json:"min_score,omitempty"`
	Appearance    string   `json:"appearance,omitempty"`
	Theme         string   `json:"theme,omitempty"`
	ArkoseCompany string   `json:"arkose_company,omitempty"`
}

var (
	envName       = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)
	captchaAction = regexp.MustCompile(`^[A-Za-z0-9_/]+$`)
	arkoseCompany = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,54}$`)
)

// Secret resolves references only for validation and the outbound request.
// The original reference survives config reformatting and admin updates.
func (v VerificationConfig) Secret() string {
	if name, ok := strings.CutPrefix(v.SecretKey, "env:"); ok {
		if !envName.MatchString(name) {
			return ""
		}
		return os.Getenv(name)
	}
	return v.SecretKey
}

func verificationMethod(s string) string {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_")
	switch s {
	case "funcaptcha", "fun_captcha":
		return "arkose"
	case "recaptcha2", "recaptcha_v2", "recaptchav2":
		return "recaptcha_v2"
	case "recaptcha3", "recaptcha_v3", "recaptchav3":
		return "recaptcha_v3"
	case "friendlycaptcha":
		return "friendly_captcha"
	}
	return s
}

func (w *SiteWAFConfig) validateVerification() error {
	v := &w.Verification
	v.Method = verificationMethod(v.Method)
	if w.VerifyMethod != "" {
		alias := verificationMethod(w.VerifyMethod)
		if alias == "" || (v.Method != "" && v.Method != alias) {
			return errors.New("verify_method must match verification.method")
		}
		v.Method = alias
		w.VerifyMethod = ""
	}
	if *v == (VerificationConfig{}) {
		return nil
	}
	switch v.Method {
	case "pow":
		if *v != (VerificationConfig{Method: "pow"}) {
			return errors.New("pow does not accept CAPTCHA settings")
		}
		return nil
	case "turnstile", "recaptcha_v2", "recaptcha_v3", "hcaptcha", "arkose", "friendly_captcha":
	default:
		return errors.New("invalid verification.method")
	}
	v.SiteKey = strings.TrimSpace(v.SiteKey)
	v.SecretKey = strings.TrimSpace(v.SecretKey)
	secret := v.Secret()
	if v.SiteKey == "" || strings.ContainsFunc(v.SiteKey, unicode.IsControl) || strings.TrimSpace(secret) == "" || secret == RedactedValue || strings.ContainsFunc(secret, unicode.IsControl) {
		return errors.New("verification requires a valid site_key and secret_key (check any env: reference)")
	}
	if v.Method == "recaptcha_v3" {
		if v.Action == "" {
			v.Action = "gymbag_verify"
		}
		if !captchaAction.MatchString(v.Action) {
			return errors.New("invalid verification.action")
		}
		if v.MinScore == nil {
			v.MinScore = new(0.5)
		}
		if math.IsNaN(*v.MinScore) || *v.MinScore < 0 || *v.MinScore > 1 {
			return errors.New("verification.min_score must be between 0 and 1")
		}
	} else if v.Action != "" || v.MinScore != nil {
		return errors.New("verification.action and min_score require recaptcha_v3")
	}
	if v.Method != "turnstile" && (v.Appearance != "" || v.Theme != "") {
		return errors.New("verification.appearance and theme require turnstile")
	}
	switch v.Appearance {
	case "", "always", "execute", "interaction-only":
	default:
		return errors.New("invalid verification.appearance")
	}
	switch v.Theme {
	case "", "auto", "light", "dark":
	default:
		return errors.New("invalid verification.theme")
	}
	if v.ArkoseCompany != "" && (v.Method != "arkose" || !arkoseCompany.MatchString(v.ArkoseCompany)) {
		return errors.New("invalid verification.arkose_company")
	}
	return nil
}

// EffectiveVerification keeps inherited keys out of serialized site overrides.
func (w *SiteWAFConfig) EffectiveVerification() VerificationConfig {
	if w.Verification.Method != "" {
		return w.Verification
	}
	if w.inheritedVerification.Method != "" {
		return w.inheritedVerification
	}
	return VerificationConfig{Method: "pow"}
}

// RestoreVerificationSecret only carries a masked credential across edits
// for the same provider and Arkose tenant.
func (w *SiteWAFConfig) RestoreVerificationSecret(previous SiteWAFConfig) {
	v := &w.Verification
	old := previous.Verification
	method := v.Method
	if method == "" {
		method = w.VerifyMethod
	}
	if v.SecretKey == RedactedValue && verificationMethod(method) == old.Method && v.ArkoseCompany == old.ArkoseCompany {
		v.SecretKey = old.SecretKey
	}
}

func (w *SiteWAFConfig) redactVerification() {
	if w.Verification.SecretKey != "" {
		w.Verification.SecretKey = RedactedValue
	}
	w.inheritedVerification = VerificationConfig{}
}

// Redacted masks credentials returned by the site endpoints.
func (s SiteConfig) Redacted() SiteConfig {
	s.WAF.redactVerification()
	return s
}

// SiteDefaults copies the WAF defaults while keeping provider inheritance
// dynamic across subsequent changes to defaults.verification.
func (w SiteWAFConfig) SiteDefaults() SiteWAFConfig {
	w.Verification = VerificationConfig{}
	w.VerifyMethod = ""
	return cloneSiteWAF(w)
}
