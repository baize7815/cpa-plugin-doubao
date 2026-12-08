package doubao

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"cpa-plugin-doubao/internal/pluginapi"
)

func (p *Plugin) handleManagementRegister(raw []byte) (any, error) {
	return pluginapi.ManagementRegistrationResponse{
		Routes: []pluginapi.ManagementRoute{
			{Method: http.MethodGet, Path: "/v0/management/doubao/api/state", Description: "豆包账号与签到状态"},
			{Method: http.MethodPost, Path: "/v0/management/doubao/api/checkin", Description: "手动签到（可指定账号）"},
			{Method: http.MethodPost, Path: "/v0/management/doubao/api/accounts", Description: "添加或更新豆包账号（粘贴 Cookie）"},
			{Method: http.MethodPost, Path: "/v0/management/doubao/api/qr/start", Description: "获取豆包扫码登录二维码"},
			{Method: http.MethodGet, Path: "/v0/management/doubao/api/qr/poll", Description: "轮询豆包扫码登录状态并自动保存账号"},
		},
		Resources: []pluginapi.ResourceRoute{
			{Path: "/panel", Menu: "豆包签到", Description: "豆包多账号每日签到面板"},
			{Path: "/login", Description: "豆包网页扫码登录页"},
		},
	}, nil
}

func (p *Plugin) handleManagementHandle(raw []byte) (any, error) {
	var req pluginapi.ManagementRequest
	_ = json.Unmarshal(raw, &req)
	path := strings.ToLower(req.Path)
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}

	switch {
	case strings.Contains(path, "/api/state"):
		return p.handlePanelState()
	case strings.Contains(path, "/api/checkin"):
		return p.handlePanelCheckin(req)
	case strings.Contains(path, "/api/accounts"):
		return p.handlePanelAddAccount(req)
	case strings.Contains(path, "/api/qr/start"):
		return p.handlePanelQRStart(req)
	case strings.Contains(path, "/api/qr/poll"):
		return p.handlePanelQRPoll(req)
	case strings.HasSuffix(path, "/login"):
		return p.handleStandaloneLogin(req)
	default:
		h := http.Header{}
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		return pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: h, Body: []byte(panelHTML)}, nil
	}
}

// panelAccount is one row in the panel response.
type panelAccount struct {
	AccountID    string `json:"account_id"`
	Label        string `json:"label"`
	Disabled     bool   `json:"disabled"`
	HasCookie    bool   `json:"has_cookie"`
	CookieMasked string `json:"cookie_masked"`
	CustomURL    bool   `json:"custom_url"`
	DoneToday    bool   `json:"done_today"`
	LastDay      string `json:"last_day"`
	LastOutcome  string `json:"last_outcome"`
	LastMessage  string `json:"last_message"`
	LastAmount   int    `json:"last_amount"`
	LastAt       string `json:"last_at"`
	PlannedAt    string `json:"planned_at"`
	Streak       int    `json:"streak"`
}

type panelState struct {
	Accounts []panelAccount `json:"accounts"`
	Config   struct {
		CheckinURL         string `json:"checkin_url"`
		CheckinMethod      string `json:"checkin_method"`
		CheckinBody        string `json:"checkin_body"`
		ExtraHeaders       string `json:"extra_headers"`
		UserAgent          string `json:"user_agent"`
		Referer            string `json:"referer"`
		AutoCheckinEnabled bool   `json:"auto_checkin_enabled"`
		AutoCheckinTime    string `json:"auto_checkin_time"`
		WindowHours        int    `json:"checkin_window_hours"`
	} `json:"config"`
	Today string `json:"today"`
	Error string `json:"error,omitempty"`
}

func (p *Plugin) handlePanelState() (any, error) {
	cfg := p.Config()
	var st panelState
	st.Today = dayKey(time.Now())
	st.Config.CheckinURL = cfg.CheckinURL
	st.Config.CheckinMethod = cfg.CheckinMethod
	st.Config.CheckinBody = cfg.CheckinBody
	st.Config.UserAgent = cfg.UserAgent
	st.Config.Referer = cfg.Referer
	st.Config.AutoCheckinEnabled = cfg.AutoCheckinEnabled
	st.Config.AutoCheckinTime = cfg.AutoCheckinTime
	st.Config.WindowHours = cfg.CheckinWindowHours
	if len(cfg.ExtraHeaders) > 0 {
		if raw, err := json.Marshal(cfg.ExtraHeaders); err == nil {
			st.Config.ExtraHeaders = string(raw)
		}
	}

	creds, err := p.listCredentials()
	if err != nil {
		st.Error = "读取凭证失败: " + err.Error()
	}
	// Drop state for accounts whose credential is gone.
	live := map[string]bool{}
	for _, cred := range creds {
		live[cred.AccountID] = true
	}
	for _, rec := range p.state.snapshot() {
		if !live[rec.AccountID] {
			p.state.forget(rec.AccountID)
		}
	}

	for _, cred := range creds {
		rec := p.state.get(cred.AccountID)
		row := panelAccount{
			AccountID:    cred.AccountID,
			Label:        cred.Label,
			Disabled:     cred.Disabled,
			HasCookie:    strings.TrimSpace(cred.Cookie) != "",
			CookieMasked: maskCookie(cred.Cookie),
			CustomURL:    strings.TrimSpace(cred.CheckinURL) != "" && cred.CheckinURL != cfg.CheckinURL,
			DoneToday:    rec.doneToday(st.Today),
			LastDay:      rec.LastDay,
			LastOutcome:  string(rec.LastOutcome),
			LastMessage:  rec.LastMessage,
			LastAmount:   rec.LastAmount,
			Streak:       rec.Streak,
		}
		if !rec.LastAt.IsZero() {
			row.LastAt = rec.LastAt.In(shanghaiZone()).Format("2006-01-02 15:04:05")
		}
		if !rec.PlannedAt.IsZero() && rec.PlannedDay == st.Today {
			row.PlannedAt = rec.PlannedAt.In(shanghaiZone()).Format("15:04")
		}
		st.Accounts = append(st.Accounts, row)
	}

	return jsonResponse(st)
}

// handlePanelCheckin runs a manual check-in for one or all accounts.
func (p *Plugin) handlePanelCheckin(req pluginapi.ManagementRequest) (any, error) {
	var body struct {
		AccountIDs []string `json:"account_ids"`
		AccountID  string   `json:"account_id"`
	}
	_ = json.Unmarshal(req.Body, &body)
	only := body.AccountIDs
	if len(only) == 0 && strings.TrimSpace(body.AccountID) != "" {
		only = []string{body.AccountID}
	}
	results := p.sched.checkinAllNow(p.ctx, only)
	return jsonResponse(map[string]any{"results": results, "today": dayKey(time.Now())})
}

// handlePanelAddAccount stores a cookie as a new credential through the host.
func (p *Plugin) handlePanelAddAccount(req pluginapi.ManagementRequest) (any, error) {
	var body struct {
		Label         string            `json:"label"`
		Cookie        string            `json:"cookie"`
		Note          string            `json:"note"`
		CheckinURL    string            `json:"checkin_url"`
		CheckinMethod string            `json:"checkin_method"`
		CheckinBody   string            `json:"checkin_body"`
		ExtraHeaders  map[string]string `json:"extra_headers"`
		UserAgent     string            `json:"user_agent"`
		Referer       string            `json:"referer"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonError(http.StatusBadRequest, "请求体不是合法 JSON")
	}
	cookie := strings.TrimSpace(body.Cookie)
	if cookie == "" {
		return jsonError(http.StatusBadRequest, "cookie 不能为空")
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "豆包账号"
	}
	cfg := p.Config()
	doc := credentialFile{
		Type:          ProviderID,
		Provider:      ProviderID,
		OAuthProvider: ProviderID,
		AuthKind:      "cookie",
		AccountID:     ProviderID + "-" + shortHash(cookie),
		Cookie:        cookie,
		Label:         label,
		DisplayName:   label,
		Note:          strings.TrimSpace(body.Note),
		CheckinURL:    strings.TrimSpace(body.CheckinURL),
		CheckinMethod: strings.ToUpper(strings.TrimSpace(body.CheckinMethod)),
		CheckinBody:   body.CheckinBody,
		ExtraHeaders:  body.ExtraHeaders,
		UserAgent:     strings.TrimSpace(body.UserAgent),
		Referer:       strings.TrimSpace(body.Referer),
		UpdatedAt:     nowRFC3339(),
	}
	// A per-account checkin_url override is only meaningful when it differs from config.
	if doc.CheckinURL == cfg.CheckinURL {
		doc.CheckinURL = ""
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return jsonError(http.StatusInternalServerError, "序列化凭证失败: "+err.Error())
	}
	if err := p.saveCredential(doc.AccountID+".json", raw); err != nil {
		return jsonError(http.StatusBadGateway, "保存凭证失败: "+err.Error())
	}
	p.state.ensure(doc.AccountID, label)
	p.logf("info", "doubao account added", map[string]any{"account_id": doc.AccountID, "label": label})
	return jsonResponse(map[string]any{"account_id": doc.AccountID, "label": label, "ok": true})
}

func jsonResponse(payload any) (any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	return pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: h, Body: body}, nil
}

func jsonError(status int, message string) (any, error) {
	body, _ := json.Marshal(map[string]any{"error": message})
	h := http.Header{}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	return pluginapi.ManagementResponse{StatusCode: status, Headers: h, Body: body}, nil
}
