package doubao

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// credentialFile is the on-disk shape of one Doubao account credential, stored by CPA in its
// oauth/ directory. Cookie is the login state; the rest is display and bookkeeping metadata.
type credentialFile struct {
	Type          string `json:"type"`
	Provider      string `json:"provider"`
	OAuthProvider string `json:"oauth_provider,omitempty"`
	AuthKind      string `json:"auth_kind,omitempty"`
	AccountID     string `json:"account_id"`
	Disabled      bool   `json:"disabled,omitempty"`

	// Cookie is the full browser cookie string for this account.
	Cookie string `json:"cookie"`
	// Label is the user-facing account name.
	Label       string `json:"label,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Note        string `json:"note,omitempty"`
	UID         string `json:"uid,omitempty"`

	// Per-account request overrides; empty means fall back to plugin config.
	CheckinURL    string            `json:"checkin_url,omitempty"`
	CheckinMethod string            `json:"checkin_method,omitempty"`
	CheckinBody   string            `json:"checkin_body,omitempty"`
	ExtraHeaders  map[string]string `json:"extra_headers,omitempty"`
	UserAgent     string            `json:"user_agent,omitempty"`
	Referer       string            `json:"referer,omitempty"`

	UpdatedAt string `json:"updated_at,omitempty"`
}

// credential is the validated runtime view of a credentialFile.
type credential struct {
	AccountID string
	Label     string
	Cookie    string
	Disabled  bool
	Note      string
	UID       string

	CheckinURL    string
	CheckinMethod string
	CheckinBody   string
	ExtraHeaders  map[string]string
	UserAgent     string
	Referer       string
}

// jsonUnmarshal is an indirection so config.go can decode without importing encoding/json twice.
var jsonUnmarshal = json.Unmarshal

// parseCredential validates raw credential JSON and resolves per-account overrides against
// the plugin configuration. It reports handled=false for files that are not ours.
func parseCredential(raw []byte, cfg PluginConfig) (credential, bool) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return credential{}, false
	}
	var doc credentialFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return credential{}, false
	}
	if doc.Type != ProviderID && doc.Provider != ProviderID && doc.OAuthProvider != ProviderID {
		return credential{}, false
	}
	cred := credential{
		AccountID:     strings.TrimSpace(doc.AccountID),
		Label:         firstNonEmpty(doc.DisplayName, doc.Label, "豆包账号"),
		Cookie:        strings.TrimSpace(doc.Cookie),
		Disabled:      doc.Disabled,
		Note:          doc.Note,
		UID:           doc.UID,
		CheckinURL:    firstNonEmpty(doc.CheckinURL, cfg.CheckinURL),
		CheckinMethod: strings.ToUpper(firstNonEmpty(doc.CheckinMethod, cfg.CheckinMethod, "POST")),
		CheckinBody:   firstNonEmpty(doc.CheckinBody, cfg.CheckinBody),
		UserAgent:     firstNonEmpty(doc.UserAgent, cfg.UserAgent, DefaultUserAgent),
		Referer:       firstNonEmpty(doc.Referer, cfg.Referer),
	}
	if len(doc.ExtraHeaders) > 0 {
		cred.ExtraHeaders = doc.ExtraHeaders
	} else {
		cred.ExtraHeaders = cfg.ExtraHeaders
	}
	if cred.AccountID == "" {
		cred.AccountID = ProviderID + "-" + shortHash(cred.Cookie)
	}
	return cred, true
}

// maskCookie renders a cookie for logs without leaking it: keeps the first and last 4 chars.
func maskCookie(cookie string) string {
	cookie = strings.TrimSpace(cookie)
	if cookie == "" {
		return "(empty)"
	}
	if len(cookie) <= 12 {
		return "***"
	}
	return cookie[:4] + "***" + cookie[len(cookie)-4:]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func shortHash(value string) string {
	sum := sha1.Sum([]byte(value))
	return hex.EncodeToString(sum[:4])
}

func nowRFC3339() string {
	return time.Now().Format(time.RFC3339)
}
