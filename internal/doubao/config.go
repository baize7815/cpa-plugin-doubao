package doubao

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ProviderID is the plugin identifier and the CPA config key under plugins.configs.
const ProviderID = "doubao"

// DefaultUserAgent carries the desktop-client marker the 天天领额度 activity page checks for.
// Without the SamanthaDoubao substring the activity rejects the request with
// 「仅支持在豆包电脑版参与」.
const DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 SamanthaDoubao/1.0"

// PluginConfig holds every knob the check-in request needs. All request-shaping fields are
// configurable because the activity endpoint is undocumented and changes without notice.
type PluginConfig struct {
	// CheckinURL is the absolute activity check-in endpoint. Empty disables check-in.
	CheckinURL string
	// CheckinMethod is the HTTP method, default POST.
	CheckinMethod string
	// CheckinBody is the raw request body, sent verbatim. Usually JSON.
	CheckinBody string
	// ExtraHeaders holds additional request headers such as x-csrf-token.
	ExtraHeaders map[string]string
	// UserAgent overrides the default desktop-client user agent.
	UserAgent string
	// Referer is sent as the Referer header when set.
	Referer string
	// TimeoutSeconds bounds a single check-in request.
	TimeoutSeconds int
	// Retry is the number of attempts on transport failure.
	Retry int
	// RetryBackoffSeconds is the base backoff between retries.
	RetryBackoffSeconds int

	// SuccessKeywords / AlreadyKeywords / AuthKeywords / RiskKeywords drive response judgement.
	SuccessKeywords []string
	AlreadyKeywords []string
	AuthKeywords    []string
	RiskKeywords    []string

	// AutoCheckinEnabled turns the daily scheduler on.
	AutoCheckinEnabled bool
	// AutoCheckinTime is the daily base time in "HH:MM" (CPA host local time).
	AutoCheckinTime string
	// CheckinWindowHours is the +/- spread around the base time, default 3.
	CheckinWindowHours int

	// StateDir holds the scheduler state file. Relative paths resolve against the CPA work dir.
	StateDir string
}

// DefaultPluginConfig returns the configuration used before the host sends config_yaml.
func DefaultPluginConfig() PluginConfig {
	return PluginConfig{
		CheckinURL:          "",
		CheckinMethod:       "POST",
		CheckinBody:         "",
		ExtraHeaders:        map[string]string{},
		UserAgent:           DefaultUserAgent,
		Referer:             "https://www.doubao.com/",
		TimeoutSeconds:      20,
		Retry:               3,
		RetryBackoffSeconds: 3,
		SuccessKeywords:     []string{"签到成功", "领取成功", "签到完成", "success"},
		AlreadyKeywords:     []string{"已签到", "已经签到", "今日已领", "重复签到", "already"},
		AuthKeywords:        []string{"未登录", "登录已过期", "unauthorized", "401", "403"},
		RiskKeywords:        []string{"风控", "验证", "captcha", "risk", "verify", "频繁"},
		AutoCheckinEnabled:  true,
		AutoCheckinTime:     "09:00",
		CheckinWindowHours:  3,
		StateDir:            filepath.Join("data", ProviderID),
	}
}

// ParsePluginConfig reads the YAML fragment the host passes at registration.
// It is a tolerant line scanner rather than a full YAML parser: plugin config blocks are
// flat key/value pairs, and this keeps the plugin dependency-free.
func ParsePluginConfig(raw []byte) PluginConfig {
	cfg := DefaultPluginConfig()
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		value = stripInlineComment(value)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch key {
		case "checkin_url":
			cfg.CheckinURL = value
		case "checkin_method":
			if value != "" {
				cfg.CheckinMethod = strings.ToUpper(value)
			}
		case "checkin_body":
			cfg.CheckinBody = value
		case "extra_headers":
			cfg.ExtraHeaders = parseInlineHeaders(value)
		case "user_agent":
			if value != "" {
				cfg.UserAgent = value
			}
		case "referer":
			cfg.Referer = value
		case "timeout_seconds":
			cfg.TimeoutSeconds = atoiDefault(value, cfg.TimeoutSeconds)
		case "retry":
			cfg.Retry = atoiDefault(value, cfg.Retry)
		case "retry_backoff_seconds":
			cfg.RetryBackoffSeconds = atoiDefault(value, cfg.RetryBackoffSeconds)
		case "success_keywords":
			cfg.SuccessKeywords = splitList(value, cfg.SuccessKeywords)
		case "already_keywords":
			cfg.AlreadyKeywords = splitList(value, cfg.AlreadyKeywords)
		case "auth_keywords":
			cfg.AuthKeywords = splitList(value, cfg.AuthKeywords)
		case "risk_keywords":
			cfg.RiskKeywords = splitList(value, cfg.RiskKeywords)
		case "auto_checkin_enabled":
			cfg.AutoCheckinEnabled = parseBool(value, cfg.AutoCheckinEnabled)
		case "auto_checkin_time":
			if value != "" {
				cfg.AutoCheckinTime = value
			}
		case "checkin_window_hours":
			cfg.CheckinWindowHours = atoiDefault(value, cfg.CheckinWindowHours)
		case "state_dir":
			if value != "" {
				cfg.StateDir = value
			}
		}
	}
	return cfg
}

// stripInlineComment removes a trailing " #" comment outside of quotes.
func stripInlineComment(value string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble && i > 0 && (value[i-1] == ' ' || value[i-1] == '\t') {
				return strings.TrimSpace(value[:i])
			}
		}
	}
	return value
}

// parseInlineHeaders accepts both a JSON object and a simple k=v,k=v form.
func parseInlineHeaders(value string) map[string]string {
	out := map[string]string{}
	value = strings.TrimSpace(value)
	if value == "" || value == "{}" || value == "null" {
		return out
	}
	if strings.HasPrefix(value, "{") {
		var decoded map[string]any
		if err := jsonUnmarshal([]byte(value), &decoded); err == nil {
			for k, v := range decoded {
				if s, ok := v.(string); ok {
					out[k] = s
				}
			}
			return out
		}
	}
	for _, pair := range strings.Split(value, ",") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" {
			out[k] = v
		}
	}
	return out
}

func splitList(value string, fallback []string) []string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

func atoiDefault(value string, fallback int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
		return n
	}
	return fallback
}

func parseBool(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "yes", "on", "1":
		return true
	case "false", "no", "off", "0":
		return false
	default:
		return fallback
	}
}

// statePath returns the scheduler state file path, honouring the env override.
func (c PluginConfig) statePath() string {
	if override := strings.TrimSpace(os.Getenv("CPA_DOUBAO_STATE_PATH")); override != "" {
		return override
	}
	dir := c.StateDir
	if dir == "" {
		dir = filepath.Join("data", ProviderID)
	}
	if !filepath.IsAbs(dir) {
		if wd, err := os.Getwd(); err == nil {
			dir = filepath.Join(wd, dir)
		}
	}
	return filepath.Join(dir, "state.json")
}
