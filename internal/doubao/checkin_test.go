package doubao

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testConfig() PluginConfig {
	cfg := DefaultPluginConfig()
	cfg.CheckinURL = "https://example.test/checkin"
	cfg.Retry = 1
	return cfg
}

func newTestPlugin() *Plugin {
	p := NewPlugin(nil)
	cfg := testConfig()
	p.mu.Lock()
	p.config = cfg
	p.mu.Unlock()
	p.state = newStateStore("")
	p.sched = newScheduler(p)
	return p
}

func TestDecodeUnicodeEscapes(t *testing.T) {
	cases := map[string]string{
		`\u7b7e\u5230\u6210\u529f`: "签到成功",
		`plain`:                    "plain",
		`\u4eca\u65e5\u5df2\u9886`: "今日已领",
	}
	for in, want := range cases {
		if got := decodeUnicodeEscapes(in); got != want {
			t.Fatalf("decodeUnicodeEscapes(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAlreadyTakesPriorityOverSuccess(t *testing.T) {
	// A "今日已签到" body usually also contains 签到; already must win.
	cfg := testConfig()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"今日已签到"}`))
	}))
	defer server.Close()

	p := newTestPlugin()
	cred := credential{AccountID: "a", Label: "A", Cookie: "sessionid=x", CheckinURL: server.URL, CheckinMethod: "POST", UserAgent: cfg.UserAgent, ExtraHeaders: map[string]string{}}
	res := p.checkin(t.Context(), cred, cfg)
	if res.Outcome != OutcomeAlready {
		t.Fatalf("outcome = %s, want %s (message %q)", res.Outcome, OutcomeAlready, res.Message)
	}
	if !res.OK() {
		t.Fatal("already outcome must count as OK for idempotency")
	}
}

func TestSuccessKeywordAndAmount(t *testing.T) {
	cfg := testConfig()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"msg":"签到成功，获得200活动额度"}`))
	}))
	defer server.Close()

	p := newTestPlugin()
	cred := credential{AccountID: "a", Label: "A", Cookie: "sessionid=x", CheckinURL: server.URL, CheckinMethod: "POST", UserAgent: cfg.UserAgent, ExtraHeaders: map[string]string{}}
	res := p.checkin(t.Context(), cred, cfg)
	if res.Outcome != OutcomeSuccess {
		t.Fatalf("outcome = %s, want success (%q)", res.Outcome, res.Message)
	}
	if res.Amount != 200 {
		t.Fatalf("amount = %d, want 200", res.Amount)
	}
}

func TestAuthFailureDetection(t *testing.T) {
	cfg := testConfig()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"msg":"未登录"}`))
	}))
	defer server.Close()

	p := newTestPlugin()
	cred := credential{AccountID: "a", Label: "A", Cookie: "sessionid=x", CheckinURL: server.URL, CheckinMethod: "POST", UserAgent: cfg.UserAgent, ExtraHeaders: map[string]string{}}
	res := p.checkin(t.Context(), cred, cfg)
	if res.Outcome != OutcomeAuthFailed {
		t.Fatalf("outcome = %s, want auth_failed (%q)", res.Outcome, res.Message)
	}
}

func TestRequestCarriesCookieAndClientUA(t *testing.T) {
	cfg := testConfig()
	var gotCookie, gotUA, gotReferer, gotCSRF string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		gotReferer = r.Header.Get("Referer")
		gotCSRF = r.Header.Get("x-csrf-token")
		_, _ = w.Write([]byte(`{"code":0,"msg":"签到成功"}`))
	}))
	defer server.Close()

	p := newTestPlugin()
	cred := credential{
		AccountID: "a", Label: "A", Cookie: "sessionid=abc", CheckinURL: server.URL,
		CheckinMethod: "POST", UserAgent: cfg.UserAgent, Referer: "https://www.doubao.com/",
		ExtraHeaders: map[string]string{"x-csrf-token": "tok"},
	}
	p.checkin(t.Context(), cred, cfg)

	if gotCookie != "sessionid=abc" {
		t.Fatalf("cookie = %q", gotCookie)
	}
	if !strings.Contains(gotUA, "SamanthaDoubao") {
		t.Fatalf("UA must carry the desktop-client marker, got %q", gotUA)
	}
	if gotReferer != "https://www.doubao.com/" {
		t.Fatalf("referer = %q", gotReferer)
	}
	if gotCSRF != "tok" {
		t.Fatalf("extra header lost, got %q", gotCSRF)
	}
}

func TestMissingURLIsSkipped(t *testing.T) {
	cfg := testConfig()
	p := newTestPlugin()
	cred := credential{AccountID: "a", Label: "A", Cookie: "sessionid=x"}
	res := p.checkin(t.Context(), cred, cfg)
	if res.Outcome != OutcomeSkipped {
		t.Fatalf("outcome = %s, want skipped", res.Outcome)
	}
}

func TestMissingCookieIsAuthFailure(t *testing.T) {
	cfg := testConfig()
	p := newTestPlugin()
	cred := credential{AccountID: "a", Label: "A", CheckinURL: cfg.CheckinURL}
	res := p.checkin(t.Context(), cred, cfg)
	if res.Outcome != OutcomeAuthFailed {
		t.Fatalf("outcome = %s, want auth_failed", res.Outcome)
	}
}

func TestStateIdempotencyAndStreak(t *testing.T) {
	store := newStateStore("")
	day := "2026-12-08"
	store.record(CheckinResult{AccountID: "a", Label: "A", Outcome: OutcomeSuccess, Day: day, At: time.Now()})
	if !store.get("a").doneToday(day) {
		t.Fatal("should be done today after a success")
	}
	if store.get("a").Streak != 1 {
		t.Fatalf("streak = %d, want 1", store.get("a").Streak)
	}
	// Same day again must not inflate the streak.
	store.record(CheckinResult{AccountID: "a", Label: "A", Outcome: OutcomeAlready, Day: day, At: time.Now()})
	if store.get("a").Streak != 1 {
		t.Fatalf("same-day rerun changed streak to %d", store.get("a").Streak)
	}
	// Next day continues the streak.
	store.record(CheckinResult{AccountID: "a", Label: "A", Outcome: OutcomeSuccess, Day: "2026-12-09", At: time.Now()})
	if store.get("a").Streak != 2 {
		t.Fatalf("streak = %d, want 2", store.get("a").Streak)
	}
	// A skipped day resets it.
	store.record(CheckinResult{AccountID: "a", Label: "A", Outcome: OutcomeSuccess, Day: "2026-12-11", At: time.Now()})
	if store.get("a").Streak != 1 {
		t.Fatalf("streak after gap = %d, want 1", store.get("a").Streak)
	}
}

func TestPlanIsStableWithinDay(t *testing.T) {
	p := newTestPlugin()
	cfg := p.Config()
	cfg.AutoCheckinTime = "09:00"
	cfg.CheckinWindowHours = 3
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.Local)

	first, ok := p.sched.planFor("a", "2026-12-08", cfg, now)
	if !ok {
		t.Fatal("expected a plan inside the window")
	}
	second, ok := p.sched.planFor("a", "2026-12-08", cfg, now)
	if !ok {
		t.Fatal("expected the persisted plan to be reusable")
	}
	if !first.Equal(second) {
		t.Fatalf("plan changed within the same day: %v vs %v", first, second)
	}
}

func TestPlanNotBackfilledAfterWindow(t *testing.T) {
	p := newTestPlugin()
	cfg := p.Config()
	cfg.AutoCheckinTime = "09:00"
	cfg.CheckinWindowHours = 1
	// 23:00 is well past the 08:00-10:00 window.
	now := time.Date(2026, 12, 8, 23, 0, 0, 0, time.Local)
	if _, ok := p.sched.planFor("fresh", "2026-12-08", cfg, now); ok {
		t.Fatal("must not plan a run after today's window has closed")
	}
}

func TestParsePluginConfig(t *testing.T) {
	raw := []byte(`
checkin_url: "https://www.doubao.com/api/checkin"
checkin_method: post
extra_headers: {"x-csrf-token":"abc"}
auto_checkin_enabled: false
auto_checkin_time: "07:30"
checkin_window_hours: 2
retry: 5
success_keywords: 签到成功,ok
`)
	cfg := ParsePluginConfig(raw)
	if cfg.CheckinURL != "https://www.doubao.com/api/checkin" {
		t.Fatalf("url = %q", cfg.CheckinURL)
	}
	if cfg.CheckinMethod != "POST" {
		t.Fatalf("method = %q, want POST", cfg.CheckinMethod)
	}
	if cfg.ExtraHeaders["x-csrf-token"] != "abc" {
		t.Fatalf("headers = %v", cfg.ExtraHeaders)
	}
	if cfg.AutoCheckinEnabled {
		t.Fatal("auto_checkin_enabled should be false")
	}
	if cfg.AutoCheckinTime != "07:30" {
		t.Fatalf("time = %q", cfg.AutoCheckinTime)
	}
	if cfg.CheckinWindowHours != 2 || cfg.Retry != 5 {
		t.Fatalf("window=%d retry=%d", cfg.CheckinWindowHours, cfg.Retry)
	}
	if len(cfg.SuccessKeywords) != 2 {
		t.Fatalf("keywords = %v", cfg.SuccessKeywords)
	}
	// Untouched fields keep defaults.
	if !strings.Contains(cfg.UserAgent, "SamanthaDoubao") {
		t.Fatalf("default UA lost: %q", cfg.UserAgent)
	}
}

func TestParseCredentialOverrides(t *testing.T) {
	cfg := testConfig()
	raw := []byte(`{"type":"doubao","account_id":"doubao-x","cookie":"sessionid=1","label":"主号","checkin_url":"https://own.test/c"}`)
	cred, handled := parseCredential(raw, cfg)
	if !handled {
		t.Fatal("should be handled")
	}
	if cred.CheckinURL != "https://own.test/c" {
		t.Fatalf("per-account url override lost: %q", cred.CheckinURL)
	}
	if cred.Label != "主号" {
		t.Fatalf("label = %q", cred.Label)
	}
	if cred.UserAgent != cfg.UserAgent {
		t.Fatalf("UA should fall back to config, got %q", cred.UserAgent)
	}
}

func TestParseCredentialRejectsForeignFile(t *testing.T) {
	if _, handled := parseCredential([]byte(`{"type":"qwenwork"}`), testConfig()); handled {
		t.Fatal("must not handle another provider's credential")
	}
	if _, handled := parseCredential([]byte(`not json`), testConfig()); handled {
		t.Fatal("must not handle malformed JSON")
	}
}

func TestMaskCookie(t *testing.T) {
	if got := maskCookie("sessionid=abcdefghijklmnop"); strings.Contains(got, "abcdefghij") {
		t.Fatalf("cookie leaked in mask: %q", got)
	}
	if got := maskCookie(""); got != "(empty)" {
		t.Fatalf("empty mask = %q", got)
	}
}

func TestParseHHMM(t *testing.T) {
	if hh, mm, ok := parseHHMM("09:30"); !ok || hh != 9 || mm != 30 {
		t.Fatalf("got %d:%d ok=%v", hh, mm, ok)
	}
	for _, bad := range []string{"", "9", "25:00", "09:99", "ab:cd"} {
		if _, _, ok := parseHHMM(bad); ok {
			t.Fatalf("%q should be invalid", bad)
		}
	}
}
