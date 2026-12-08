package doubao

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// CheckinOutcome classifies one check-in attempt.
type CheckinOutcome string

const (
	// OutcomeSuccess means the activity granted today's quota.
	OutcomeSuccess CheckinOutcome = "success"
	// OutcomeAlready means today was already claimed; treated as success for idempotency.
	OutcomeAlready CheckinOutcome = "already"
	// OutcomeAuthFailed means the cookie is no longer valid.
	OutcomeAuthFailed CheckinOutcome = "auth_failed"
	// OutcomeRisk means the request likely tripped risk control.
	OutcomeRisk CheckinOutcome = "risk"
	// OutcomeFailed means anything else went wrong.
	OutcomeFailed CheckinOutcome = "failed"
	// OutcomeSkipped means the account is not eligible to check in right now.
	OutcomeSkipped CheckinOutcome = "skipped"
)

// CheckinResult is the per-account outcome surfaced in the panel and state file.
type CheckinResult struct {
	AccountID string         `json:"account_id"`
	Label     string         `json:"label"`
	Outcome   CheckinOutcome `json:"outcome"`
	Message   string         `json:"message"`
	Amount    int            `json:"amount,omitempty"`
	Status    int            `json:"status,omitempty"`
	At        time.Time      `json:"at"`
	Day       string         `json:"day"`

	// retryable marks a transport-level failure worth another attempt. It is not serialised.
	retryable bool
}

// OK reports whether the outcome counts as a completed check-in for today.
func (r CheckinResult) OK() bool {
	return r.Outcome == OutcomeSuccess || r.Outcome == OutcomeAlready
}

var amountPattern = regexp.MustCompile(`(\d+)\s*(?:活动)?额度`)
var unicodeEscapePattern = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)

// decodeUnicodeEscapes unescapes \uXXXX sequences so keyword matching works on responses
// that the endpoint returns with escaped Chinese text.
func decodeUnicodeEscapes(s string) string {
	if !strings.Contains(s, `\u`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+5 < len(s) && s[i+1] == 'u' {
			if n, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil {
				b.WriteRune(rune(n))
				i += 6
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// checkin performs one check-in attempt for a credential, with retries on transport failure.
// It never returns an error: every failure mode is reported as a classified outcome so the
// scheduler can persist and display it.
func (p *Plugin) checkin(ctx context.Context, cred credential, cfg PluginConfig) CheckinResult {
	result := CheckinResult{
		AccountID: cred.AccountID,
		Label:     cred.Label,
		Outcome:   OutcomeFailed,
		At:        time.Now(),
		Day:       dayKey(time.Now()),
	}

	if strings.TrimSpace(cred.Cookie) == "" {
		result.Outcome = OutcomeAuthFailed
		result.Message = "凭证缺少 cookie"
		return result
	}
	if strings.TrimSpace(cred.CheckinURL) == "" {
		result.Outcome = OutcomeSkipped
		result.Message = "未配置 checkin_url，无法签到"
		return result
	}

	attempts := cfg.Retry
	if attempts < 1 {
		attempts = 1
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	backoff := time.Duration(cfg.RetryBackoffSeconds) * time.Second
	if backoff <= 0 {
		backoff = 3 * time.Second
	}

	var last CheckinResult
	for attempt := 1; attempt <= attempts; attempt++ {
		last = p.checkinOnce(ctx, cred, cfg, timeout)
		last.AccountID = cred.AccountID
		last.Label = cred.Label
		last.At = time.Now()
		last.Day = dayKey(last.At)
		// Only transport-level failures are worth retrying; a decided outcome is final.
		if last.Outcome != OutcomeFailed || !last.retryable {
			return last
		}
		if attempt == attempts {
			break
		}
		jitter := time.Duration(rand.Int63n(int64(backoff)/2 + 1))
		select {
		case <-ctx.Done():
			last.Message = "已取消"
			return last
		case <-time.After(backoff + jitter):
		}
	}
	return last
}

// checkinOnce issues a single HTTP request and classifies the response.
func (p *Plugin) checkinOnce(ctx context.Context, cred credential, cfg PluginConfig, timeout time.Duration) CheckinResult {
	result := CheckinResult{Outcome: OutcomeFailed, At: time.Now(), Day: dayKey(time.Now())}

	method := cred.CheckinMethod
	if method == "" {
		method = http.MethodPost
	}
	var body io.Reader
	if cred.CheckinBody != "" && method != http.MethodGet && method != http.MethodHead {
		body = strings.NewReader(cred.CheckinBody)
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, cred.CheckinURL, body)
	if err != nil {
		result.Message = "构造请求失败: " + err.Error()
		return result
	}
	req.Header.Set("Cookie", cred.Cookie)
	req.Header.Set("User-Agent", cred.UserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if cred.Referer != "" {
		req.Header.Set("Referer", cred.Referer)
	}
	if cred.CheckinBody != "" && method != http.MethodGet && method != http.MethodHead {
		if strings.HasPrefix(strings.TrimSpace(cred.CheckinBody), "{") {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	for k, v := range cred.ExtraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := p.httpClient().Do(req)
	if err != nil {
		result.Message = "请求失败: " + err.Error()
		result.retryable = true
		return result
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	result.Status = resp.StatusCode
	text := decodeUnicodeEscapes(string(raw))
	lower := strings.ToLower(text)

	// Judgement order matters: "already" responses usually also contain the word 签到,
	// so they must be matched before the success keywords.
	switch {
	case containsAny(text, lower, cfg.AlreadyKeywords):
		result.Outcome = OutcomeAlready
		result.Message = firstNonEmpty(extractMessage(text), "今日已签到")
		result.Amount = extractAmount(text)
		return result
	case containsAny(text, lower, cfg.SuccessKeywords) || resp.StatusCode >= 200 && resp.StatusCode < 300 && looksLikeSuccessJSON(text):
		result.Outcome = OutcomeSuccess
		result.Message = firstNonEmpty(extractMessage(text), "签到成功")
		result.Amount = extractAmount(text)
		return result
	case containsAny(text, lower, cfg.RiskKeywords):
		result.Outcome = OutcomeRisk
		result.Message = firstNonEmpty(extractMessage(text), "疑似触发风控")
		return result
	case containsAny(text, lower, cfg.AuthKeywords) || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		result.Outcome = OutcomeAuthFailed
		result.Message = firstNonEmpty(extractMessage(text), "登录态已失效，请重新获取 cookie")
		return result
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		// 2xx with no recognised keyword: report success but keep the raw text so the
		// user can adjust keywords if the endpoint changed.
		result.Outcome = OutcomeSuccess
		result.Message = firstNonEmpty(extractMessage(text), "已提交（未识别到明确关键词）")
		result.Amount = extractAmount(text)
		return result
	default:
		result.Outcome = OutcomeFailed
		result.Message = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(text, 200))
		result.retryable = resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return result
	}
}

func containsAny(text, lower string, keywords []string) bool {
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		if strings.Contains(text, kw) || strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// looksLikeSuccessJSON reports whether a 2xx body carries an explicit success-ish JSON field.
func looksLikeSuccessJSON(text string) bool {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var decoded map[string]any
	if err := jsonUnmarshal([]byte(trimmed), &decoded); err != nil {
		return false
	}
	if code, ok := decoded["code"]; ok {
		switch v := code.(type) {
		case float64:
			return v == 0
		case string:
			return v == "0" || strings.EqualFold(v, "ok")
		}
	}
	if status, ok := decoded["status"]; ok {
		if s, ok := status.(string); ok {
			return strings.EqualFold(s, "success") || s == "0"
		}
	}
	return false
}

// extractMessage pulls a human-readable message out of a JSON response, falling back to "".
func extractMessage(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var decoded map[string]any
	if err := jsonUnmarshal([]byte(trimmed), &decoded); err != nil {
		return ""
	}
	for _, key := range []string{"msg", "message", "err_msg", "errmsg", "desc", "description", "data"} {
		if v, ok := decoded[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	// Some endpoints nest the message one level deeper under data.
	if data, ok := decoded["data"].(map[string]any); ok {
		for _, key := range []string{"msg", "message", "desc"} {
			if s, ok := data[key].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

// extractAmount finds a granted-quota number in the response, best effort only.
func extractAmount(text string) int {
	if m := amountPattern.FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	return 0
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// dayKey returns the Asia/Shanghai calendar day, which is what the activity resets on.
func dayKey(t time.Time) string {
	return t.In(shanghaiZone()).Format("2006-01-02")
}

func shanghaiZone() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}
