package config

import (
	"errors"
	"strconv"
	"strings"
)

func parseVerification(item statementItem, w *SiteWAFConfig) (bool, error) {
	if len(item.words) == 0 {
		return false, nil
	}
	name := strings.ToLower(item.words[0])
	args := item.words[1:]
	switch {
	case name == "verify_method":
		if len(args) != 1 || item.sub != nil {
			return true, errors.New("verify_method requires one method")
		}
		w.VerifyMethod = args[0]
	case name == "verification":
		if len(args) > 1 || (len(args) == 0 && item.sub == nil) {
			return true, errors.New("verification requires a method or block")
		}
		if len(args) == 1 {
			w.Verification.Method = args[0]
		}
		if item.sub != nil {
			for _, sub := range item.sub.body {
				if sub.sub != nil || len(sub.words) != 2 {
					return true, errors.New("verification options require one value")
				}
				if err := setVerificationOption(&w.Verification, strings.ToLower(sub.words[0]), sub.words[1]); err != nil {
					return true, err
				}
			}
		}
	case strings.HasPrefix(name, "verification."):
		if len(args) != 1 || item.sub != nil {
			return true, errors.New("verification options require one value")
		}
		return true, setVerificationOption(&w.Verification, strings.TrimPrefix(name, "verification."), args[0])
	default:
		return false, nil
	}
	return true, nil
}

func setVerificationOption(v *VerificationConfig, name, value string) error {
	switch name {
	case "method":
		v.Method = value
	case "site_key":
		v.SiteKey = value
	case "secret_key":
		v.SecretKey = value
	case "action":
		v.Action = value
	case "min_score":
		score, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return errors.New("invalid verification.min_score")
		}
		v.MinScore = &score
	case "appearance":
		v.Appearance = value
	case "theme":
		v.Theme = value
	case "arkose_company":
		v.ArkoseCompany = value
	default:
		return errors.New("unknown verification option")
	}
	return nil
}

func formatVerification(w SiteWAFConfig) []string {
	v := w.Verification
	if v.Method == "" {
		v.Method = w.VerifyMethod
	}
	if v.Method == "" {
		return nil
	}
	if v.Method == "pow" {
		return []string{"    verify_method pow"}
	}
	lines := []string{"    verification " + v.Method + " {"}
	add := func(name, value string) {
		if value != "" {
			lines = append(lines, "        "+name+" "+quoteIfNeeded(value))
		}
	}
	add("site_key", v.SiteKey)
	add("secret_key", v.SecretKey)
	add("action", v.Action)
	if v.MinScore != nil {
		add("min_score", strconv.FormatFloat(*v.MinScore, 'f', -1, 64))
	}
	add("appearance", v.Appearance)
	add("theme", v.Theme)
	add("arkose_company", v.ArkoseCompany)
	return append(lines, "    }")
}
