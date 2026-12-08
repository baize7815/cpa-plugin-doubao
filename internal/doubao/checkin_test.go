package doubao

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cpa-plugin-doubao/internal/pluginabi"
	"cpa-plugin-doubao/internal/pluginapi"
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

func newMockPassportServer(t *testing.T, polls *atomic.Int32) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/":
			http.SetCookie(w, &http.Cookie{Name: "ttwid", Value: "ttwid_val", Path: "/"})
			_, _ = w.Write([]byte("ok"))
		case "/passport/web/get_qrcode/":
			if r.URL.Query().Get("aid") != doubaoPassportAID {
				t.Errorf("unexpected aid: %s", r.URL.Query().Get("aid"))
			}
			http.SetCookie(w, &http.Cookie{Name: "passport_csrf_token", Value: "csrf_123", Path: "/"})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"message":"success","data":{"error_code":0,"token":"qr_tok_1","qrcode":"iVBORw0KGgo=","qrcode_index_url":"https://www.doubao.com/flow-account/scan-login?token=qr_tok_1"}}`))
		case "/passport/web/check_qrconnect/":
			if got := r.Header.Get("x-tt-passport-csrf-token"); got != "csrf_123" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"message":"error","data":{"error_code":2035,"description":"非法请求"}}`))
				return
			}
			n := polls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			switch n {
			case 1:
				_, _ = w.Write([]byte(`{"message":"success","data":{"error_code":0,"status":"new"}}`))
			case 2:
				_, _ = w.Write([]byte(`{"message":"success","data":{"error_code":0,"status":"scanned"}}`))
			default:
				http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "sess_secret_999", Path: "/"})
				_, _ = w.Write([]byte(`{"message":"success","data":{"error_code":0,"status":"confirmed","redirect_url":"` + srv.URL + `/sso/cb"}}`))
			}
		case "/sso/cb":
			http.SetCookie(w, &http.Cookie{Name: "sid_tt", Value: "sid_888", Path: "/"})
			_, _ = w.Write([]byte("cb"))
		case "/passport/account/info/v2/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"message":"success","data":{"user_id_str":"77665544","screen_name":"测试豆包号"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func TestOAuthQRLoginLifecycle(t *testing.T) {
	var polls atomic.Int32
	srv := newMockPassportServer(t, &polls)
	defer srv.Close()

	p := newTestPlugin()
	p.baseURL = srv.URL

	startRaw, _ := json.Marshal(pluginapi.AuthLoginStartRequest{
		Provider: ProviderID,
		BaseURL:  "http://127.0.0.1:8317/v0/management/oauth-callback",
	})
	startOut, err := p.HandleMethod(pluginabi.MethodAuthLoginStart, startRaw)
	if err != nil {
		t.Fatalf("auth.login.start error: %v", err)
	}
	startResp := startOut.(pluginapi.AuthLoginStartResponse)
	if startResp.State == "" || !strings.HasPrefix(startResp.URL, "/v0/resource/plugins/doubao/login?state=") {
		t.Fatalf("unexpected start response: %+v", startResp)
	}

	// Render standalone login HTML via resource route.
	loginReqRaw, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   "/v0/resource/plugins/doubao/login",
		Query:  url.Values{"state": []string{startResp.State}},
	})
	loginPageOut, err := p.HandleMethod(pluginabi.MethodManagementHandle, loginReqRaw)
	if err != nil {
		t.Fatalf("standalone login page error: %v", err)
	}
	loginPage := loginPageOut.(pluginapi.ManagementResponse)
	if loginPage.StatusCode != http.StatusOK || !strings.Contains(string(loginPage.Body), "data:image/png;base64,iVBORw0KGgo=") {
		t.Fatalf("unexpected standalone login page: code=%d", loginPage.StatusCode)
	}

	pollReqRaw, _ := json.Marshal(pluginapi.AuthLoginPollRequest{Provider: ProviderID, State: startResp.State})

	// Poll 1: new -> pending
	out1, err := p.HandleMethod(pluginabi.MethodAuthLoginPoll, pollReqRaw)
	if err != nil || out1.(pluginapi.AuthLoginPollResponse).Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("poll 1 unexpected: %+v err=%v", out1, err)
	}
	// Poll 2: scanned -> pending
	out2, err := p.HandleMethod(pluginabi.MethodAuthLoginPoll, pollReqRaw)
	if err != nil || out2.(pluginapi.AuthLoginPollResponse).Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("poll 2 unexpected: %+v err=%v", out2, err)
	}
	// Poll 3: confirmed -> success with cookies & nickname
	out3, err := p.HandleMethod(pluginabi.MethodAuthLoginPoll, pollReqRaw)
	if err != nil {
		t.Fatalf("poll 3 error: %v", err)
	}
	done := out3.(pluginapi.AuthLoginPollResponse)
	if done.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("poll 3 status = %s (%s), want success", done.Status, done.Message)
	}
	if done.Auth.ID != "doubao-77665544" || done.Auth.Label != "测试豆包号" {
		t.Fatalf("unexpected auth identity: id=%q label=%q", done.Auth.ID, done.Auth.Label)
	}
	cred, handled := parseCredential(done.Auth.StorageJSON, p.Config())
	if !handled || !strings.Contains(cred.Cookie, "sessionid=sess_secret_999") || !strings.Contains(cred.Cookie, "sid_tt=sid_888") {
		t.Fatalf("saved cookie missing expected tokens: handled=%v cookie=%q", handled, cred.Cookie)
	}
}

func TestPanelQRStartAndPollPersistsViaHost(t *testing.T) {
	var polls atomic.Int32
	polls.Store(2) // Jump straight to confirmed on first poll.
	srv := newMockPassportServer(t, &polls)
	defer srv.Close()

	var savedName string
	var savedJSON []byte
	p := newTestPlugin()
	p.baseURL = srv.URL
	p.SetHostCall(func(method string, payload []byte) ([]byte, error) {
		if method == "host.auth.save" {
			var in struct {
				Name string          `json:"name"`
				JSON json.RawMessage `json:"json"`
			}
			_ = json.Unmarshal(payload, &in)
			savedName = in.Name
			savedJSON = in.JSON
			return []byte(`{"ok":true,"result":{}}`), nil
		}
		return []byte(`{"ok":true,"result":{}}`), nil
	})

	startReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/doubao/api/qr/start",
		Body:   []byte(`{"label":"我的主号","note":"自动扫码"}`),
	})
	startOut, err := p.HandleMethod(pluginabi.MethodManagementHandle, startReq)
	if err != nil {
		t.Fatalf("panel qr start error: %v", err)
	}
	var startBody struct {
		State  string `json:"state"`
		QRCode string `json:"qrcode"`
	}
	_ = json.Unmarshal(startOut.(pluginapi.ManagementResponse).Body, &startBody)
	if startBody.State == "" || !strings.HasPrefix(startBody.QRCode, "data:image/png;base64,") {
		t.Fatalf("unexpected panel qr start body: %+v", startBody)
	}

	pollReq, _ := json.Marshal(pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   "/v0/management/doubao/api/qr/poll",
		Query:  url.Values{"state": []string{startBody.State}},
	})
	pollOut, err := p.HandleMethod(pluginabi.MethodManagementHandle, pollReq)
	if err != nil {
		t.Fatalf("panel qr poll error: %v", err)
	}
	var view qrPollView
	_ = json.Unmarshal(pollOut.(pluginapi.ManagementResponse).Body, &view)
	if view.Status != "confirmed" || view.Label != "我的主号" {
		t.Fatalf("unexpected poll view: %+v", view)
	}
	if savedName != "doubao-77665544.json" || !strings.Contains(string(savedJSON), "sess_secret_999") {
		t.Fatalf("host.auth.save not called properly: name=%q json=%s", savedName, string(savedJSON))
	}
}
