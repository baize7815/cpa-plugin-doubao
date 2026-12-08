package doubao

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cpa-plugin-doubao/internal/pluginabi"
	"cpa-plugin-doubao/internal/pluginapi"
)

const (
	defaultDoubaoBaseURL = "https://www.doubao.com"
	doubaoPassportAID    = "497858"
	doubaoPassportSDKVer = "2.2.12-beta.0"
	qrSessionTTL         = 10 * time.Minute
)

type qrSession struct {
	mu        sync.Mutex
	state     string
	baseURL   string
	label     string
	note      string
	token     string
	qrCode    string
	indexURL  string
	csrfToken string
	jar       http.CookieJar
	client    *http.Client
	createdAt time.Time
	expiresAt time.Time
	status    string // new, scanned, confirmed, expired, error
	message   string
	savedCred *credentialFile
	savedRaw  []byte
	savedAuth *pluginapi.AuthData
	persisted bool
}

type qrPollView struct {
	State     string `json:"state"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	AccountID string `json:"account_id,omitempty"`
	Label     string `json:"label,omitempty"`
}

func (p *Plugin) passportBaseURL() string {
	p.mu.RLock()
	base := strings.TrimRight(strings.TrimSpace(p.baseURL), "/")
	p.mu.RUnlock()
	if base == "" {
		return defaultDoubaoBaseURL
	}
	return base
}

func (p *Plugin) sweepQRSessions(all bool) {
	p.qrMu.Lock()
	defer p.qrMu.Unlock()
	if all {
		p.qrSessions = map[string]*qrSession{}
		return
	}
	now := time.Now()
	for k, s := range p.qrSessions {
		if now.Sub(s.createdAt) > qrSessionTTL+2*time.Minute {
			delete(p.qrSessions, k)
		}
	}
}

func randomHexState(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// startQRSession requests a fresh Doubao Passport QR code with an isolated cookie jar.
func (p *Plugin) startQRSession(ctx context.Context, label, note string) (*qrSession, error) {
	p.sweepQRSessions(false)

	state, err := randomHexState(16)
	if err != nil {
		return nil, fmt.Errorf("生成登录会话失败: %w", err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("初始化 Cookie 容器失败: %w", err)
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 20 * time.Second,
	}

	base := p.passportBaseURL()
	ua := firstNonEmpty(p.Config().UserAgent, DefaultUserAgent)

	// Warm up /chat/ best-effort to obtain initial ttwid cookie before calling passport.
	warmCtx, warmCancel := context.WithTimeout(ctx, 8*time.Second)
	if warmReq, errReq := http.NewRequestWithContext(warmCtx, http.MethodGet, base+"/chat/", nil); errReq == nil {
		warmReq.Header.Set("User-Agent", ua)
		if warmResp, errDo := client.Do(warmReq); errDo == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(warmResp.Body, 64<<10))
			_ = warmResp.Body.Close()
		}
	}
	warmCancel()

	q := url.Values{}
	q.Set("aid", doubaoPassportAID)
	q.Set("next", base+"/chat/")
	q.Set("service", base)
	q.Set("account_sdk_source", "web")
	q.Set("sdk_version", doubaoPassportSDKVer)
	q.Set("language", "zh")

	qrURL := base + "/passport/web/get_qrcode/?" + q.Encode()
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, qrURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", base+"/chat/")
	req.Header.Set("Accept", "application/json, text/plain, */*")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求豆包二维码失败: %w", err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	var parsed struct {
		Message string `json:"message"`
		Data    struct {
			ErrorCode      int    `json:"error_code"`
			Description    string `json:"description"`
			Token          string `json:"token"`
			QRCode         string `json:"qrcode"`
			QRCodeIndexURL string `json:"qrcode_index_url"`
			ExpireTime     int64  `json:"expire_time"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析豆包二维码响应失败 (HTTP %d): %w", resp.StatusCode, err)
	}
	if parsed.Data.ErrorCode != 0 || strings.TrimSpace(parsed.Data.Token) == "" || strings.TrimSpace(parsed.Data.QRCode) == "" {
		desc := firstNonEmpty(parsed.Data.Description, parsed.Message, fmt.Sprintf("error_code=%d", parsed.Data.ErrorCode))
		return nil, fmt.Errorf("获取豆包二维码失败: %s", desc)
	}

	qrImg := strings.TrimSpace(parsed.Data.QRCode)
	if !strings.HasPrefix(qrImg, "data:image/") {
		qrImg = "data:image/png;base64," + qrImg
	}

	now := time.Now()
	expiresAt := now.Add(qrSessionTTL)
	if parsed.Data.ExpireTime > now.Unix() {
		if exp := time.Unix(parsed.Data.ExpireTime, 0); exp.Before(expiresAt) {
			expiresAt = exp
		}
	}

	sess := &qrSession{
		state:     state,
		baseURL:   base,
		label:     strings.TrimSpace(label),
		note:      strings.TrimSpace(note),
		token:     strings.TrimSpace(parsed.Data.Token),
		qrCode:    qrImg,
		indexURL:  strings.TrimSpace(parsed.Data.QRCodeIndexURL),
		csrfToken: cookieFromJar(jar, base, "passport_csrf_token", "passport_csrf_token_default"),
		jar:       jar,
		client:    client,
		createdAt: now,
		expiresAt: expiresAt,
		status:    "new",
		message:   "请使用手机「豆包 App」或「抖音 App」扫码登录",
	}

	p.qrMu.Lock()
	if p.qrSessions == nil {
		p.qrSessions = map[string]*qrSession{}
	}
	p.qrSessions[state] = sess
	p.qrMu.Unlock()

	return sess, nil
}

func (p *Plugin) getQRSession(state string) *qrSession {
	state = strings.TrimSpace(state)
	if state == "" {
		return nil
	}
	p.qrMu.Lock()
	defer p.qrMu.Unlock()
	return p.qrSessions[state]
}

// pollQRSession checks the upstream QR login state and builds the Doubao credential on confirmation.
func (p *Plugin) pollQRSession(ctx context.Context, state string, persistToHost bool) (qrPollView, *pluginapi.AuthData, error) {
	sess := p.getQRSession(state)
	if sess == nil {
		return qrPollView{State: state, Status: "expired", Message: "扫码会话不存在或已过期，请重新获取二维码"}, nil, nil
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()

	if sess.savedAuth != nil && sess.savedCred != nil {
		if persistToHost && !sess.persisted {
			if err := p.persistQRCredential(sess); err != nil {
				return qrPollView{State: sess.state, Status: "error", Message: "保存凭证失败: " + err.Error()}, nil, err
			}
		}
		return qrPollView{
			State:     sess.state,
			Status:    "confirmed",
			Message:   sess.message,
			AccountID: sess.savedCred.AccountID,
			Label:     sess.savedCred.Label,
		}, sess.savedAuth, nil
	}

	if sess.status == "expired" || time.Now().After(sess.expiresAt) {
		sess.status = "expired"
		sess.message = "二维码已过期，请点击刷新重新获取"
		return qrPollView{State: sess.state, Status: "expired", Message: sess.message}, nil, nil
	}

	ua := firstNonEmpty(p.Config().UserAgent, DefaultUserAgent)
	q := url.Values{}
	q.Set("aid", doubaoPassportAID)
	q.Set("token", sess.token)
	q.Set("next", sess.baseURL+"/chat/")
	q.Set("service", sess.baseURL)
	q.Set("account_sdk_source", "web")
	q.Set("sdk_version", doubaoPassportSDKVer)
	q.Set("language", "zh")

	chkURL := sess.baseURL + "/passport/web/check_qrconnect/?" + q.Encode()
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, chkURL, nil)
	if err != nil {
		return qrPollView{State: sess.state, Status: "error", Message: err.Error()}, nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", sess.baseURL+"/chat/")
	req.Header.Set("Origin", sess.baseURL)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	csrf := firstNonEmpty(cookieFromJar(sess.jar, sess.baseURL, "passport_csrf_token", "passport_csrf_token_default"), sess.csrfToken)
	if csrf != "" {
		sess.csrfToken = csrf
		req.Header.Set("x-tt-passport-csrf-token", csrf)
	}

	resp, err := sess.client.Do(req)
	if err != nil {
		// Transient network hiccup: keep session alive for the next poll tick.
		return qrPollView{State: sess.state, Status: sess.status, Message: "等待扫码结果（网络重试中）…"}, nil, nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()

	var parsed struct {
		Message string `json:"message"`
		Data    struct {
			ErrorCode   int             `json:"error_code"`
			Description string          `json:"description"`
			Status      string          `json:"status"`
			RedirectURL string          `json:"redirect_url"`
			UserData    json.RawMessage `json:"user_data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return qrPollView{State: sess.state, Status: sess.status, Message: "等待扫码响应…"}, nil, nil
	}

	if parsed.Data.ErrorCode != 0 {
		desc := firstNonEmpty(parsed.Data.Description, parsed.Message, fmt.Sprintf("error_code=%d", parsed.Data.ErrorCode))
		lower := strings.ToLower(desc)
		if strings.Contains(desc, "过期") || strings.Contains(desc, "失效") || strings.Contains(lower, "expire") {
			sess.status = "expired"
			sess.message = "二维码已过期，请刷新二维码"
			return qrPollView{State: sess.state, Status: "expired", Message: sess.message}, nil, nil
		}
		sess.status = "error"
		sess.message = "扫码校验失败: " + desc
		return qrPollView{State: sess.state, Status: "error", Message: sess.message}, nil, nil
	}

	switch strings.ToLower(strings.TrimSpace(parsed.Data.Status)) {
	case "", "new":
		sess.status = "new"
		sess.message = "请使用手机「豆包 App」或「抖音 App」扫码登录"
		return qrPollView{State: sess.state, Status: "new", Message: sess.message}, nil, nil
	case "scanned":
		sess.status = "scanned"
		sess.message = "已扫码，请在手机上点击「确认登录」"
		return qrPollView{State: sess.state, Status: "scanned", Message: sess.message}, nil, nil
	case "expired", "refused", "canceled", "cancelled":
		sess.status = "expired"
		sess.message = "二维码已失效或已取消，请重新获取"
		return qrPollView{State: sess.state, Status: "expired", Message: sess.message}, nil, nil
	case "confirmed":
		return p.finalizeQRSession(ctx, sess, parsed.Data.RedirectURL, parsed.Data.UserData, ua, persistToHost)
	default:
		sess.status = parsed.Data.Status
		return qrPollView{State: sess.state, Status: sess.status, Message: "等待手机确认…"}, nil, nil
	}
}

func (p *Plugin) finalizeQRSession(ctx context.Context, sess *qrSession, redirectURL string, rawUserData json.RawMessage, ua string, persistToHost bool) (qrPollView, *pluginapi.AuthData, error) {
	// Follow SSO callback redirect if provided so any domain cookies are deposited into sess.jar.
	if target := resolveRedirectURL(sess.baseURL, redirectURL); target != "" {
		rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		if rReq, err := http.NewRequestWithContext(rCtx, http.MethodGet, target, nil); err == nil {
			rReq.Header.Set("User-Agent", ua)
			rReq.Header.Set("Referer", sess.baseURL+"/chat/")
			if rResp, errDo := sess.client.Do(rReq); errDo == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(rResp.Body, 64<<10))
				_ = rResp.Body.Close()
			}
		}
		cancel()
	}

	uid, nickname := extractPassportUser(rawUserData)
	if uid == "" || nickname == "" {
		u2, n2 := fetchPassportAccountInfo(ctx, sess.client, sess.baseURL, ua)
		uid = firstNonEmpty(uid, u2)
		nickname = firstNonEmpty(nickname, n2)
	}

	cookieStr := serializeJarCookies(sess.jar, sess.baseURL, defaultDoubaoBaseURL)
	if cookieStr == "" {
		sess.status = "error"
		sess.message = "登录已确认，但未能提取到有效 Cookie，请重试"
		return qrPollView{State: sess.state, Status: "error", Message: sess.message}, nil, fmt.Errorf("%s", sess.message)
	}

	accountID := ProviderID + "-" + shortHash(cookieStr)
	if uid != "" {
		accountID = ProviderID + "-" + sanitizeIDPart(uid)
	}
	fallbackLabel := "豆包账号"
	if uid != "" {
		suffix := uid
		if len(suffix) > 4 {
			suffix = suffix[len(suffix)-4:]
		}
		fallbackLabel = "豆包-" + suffix
	}
	label := firstNonEmpty(sess.label, nickname, fallbackLabel)

	doc := credentialFile{
		Type:          ProviderID,
		Provider:      ProviderID,
		OAuthProvider: ProviderID,
		AuthKind:      "qrcode",
		AccountID:     accountID,
		Cookie:        cookieStr,
		Label:         label,
		DisplayName:   label,
		Note:          sess.note,
		UID:           uid,
		UpdatedAt:     nowRFC3339(),
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return qrPollView{State: sess.state, Status: "error", Message: err.Error()}, nil, err
	}

	auth := pluginapi.AuthData{
		Provider:         ProviderID,
		ID:               doc.AccountID,
		FileName:         doc.AccountID + ".json",
		Label:            doc.Label,
		StorageJSON:      rawDoc,
		Metadata:         map[string]any{"label": doc.Label, "note": doc.Note, "uid": doc.UID},
		Attributes:       map[string]string{"auth_provider": ProviderID},
		NextRefreshAfter: time.Now().Add(24 * time.Hour),
	}

	sess.savedCred = &doc
	sess.savedRaw = rawDoc
	sess.savedAuth = &auth
	sess.status = "confirmed"
	sess.message = "登录成功：" + doc.Label

	if persistToHost {
		if err := p.persistQRCredential(sess); err != nil {
			return qrPollView{State: sess.state, Status: "error", Message: "保存凭证失败: " + err.Error()}, nil, err
		}
	} else {
		p.state.ensure(doc.AccountID, doc.Label)
	}

	return qrPollView{
		State:     sess.state,
		Status:    "confirmed",
		Message:   sess.message,
		AccountID: doc.AccountID,
		Label:     doc.Label,
	}, &auth, nil
}

func (p *Plugin) persistQRCredential(sess *qrSession) error {
	if sess.persisted || sess.savedCred == nil || len(sess.savedRaw) == 0 {
		return nil
	}
	if err := p.saveCredential(sess.savedCred.AccountID+".json", sess.savedRaw); err != nil {
		return err
	}
	sess.persisted = true
	p.state.ensure(sess.savedCred.AccountID, sess.savedCred.Label)
	p.logf("info", "doubao account added via qr login", map[string]any{
		"account_id": sess.savedCred.AccountID,
		"label":      sess.savedCred.Label,
		"uid":        sess.savedCred.UID,
	})
	return nil
}

// handleAuthLoginStart implements CPA's native OAuth login button for Doubao.
func (p *Plugin) handleAuthLoginStart(raw []byte) (any, error) {
	var req pluginapi.AuthLoginStartRequest
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req)
	}
	label := ""
	if req.Metadata != nil {
		if v, ok := req.Metadata["label"].(string); ok {
			label = v
		}
	}
	sess, err := p.startQRSession(p.ctx, label, "")
	if err != nil {
		return nil, pluginabi.NewError("qr_start_failed", err.Error(), http.StatusBadGateway)
	}

	loginURL := buildResourceLoginURL(req.BaseURL, sess.state)
	return pluginapi.AuthLoginStartResponse{
		Provider:  ProviderID,
		URL:       loginURL,
		State:     sess.state,
		ExpiresAt: sess.expiresAt,
	}, nil
}

// handleAuthLoginPoll implements CPA's native OAuth login polling for Doubao.
func (p *Plugin) handleAuthLoginPoll(raw []byte) (any, error) {
	var req pluginapi.AuthLoginPollRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode auth.login.poll: %w", err)
	}
	view, auth, _ := p.pollQRSession(p.ctx, req.State, false)
	switch view.Status {
	case "confirmed":
		if auth != nil {
			return pluginapi.AuthLoginPollResponse{
				Status:  pluginapi.AuthLoginStatusSuccess,
				Message: view.Message,
				Auth:    *auth,
			}, nil
		}
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "登录完成但未生成凭证"}, nil
	case "expired", "error":
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusError,
			Message: view.Message,
		}, nil
	default:
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusPending,
			Message: view.Message,
		}, nil
	}
}

// handlePanelQRStart starts a QR login session from the control panel.
func (p *Plugin) handlePanelQRStart(req pluginapi.ManagementRequest) (any, error) {
	var body struct {
		Label string `json:"label"`
		Note  string `json:"note"`
	}
	if len(req.Body) > 0 {
		_ = json.Unmarshal(req.Body, &body)
	}
	sess, err := p.startQRSession(p.ctx, body.Label, body.Note)
	if err != nil {
		return jsonError(http.StatusBadGateway, err.Error())
	}
	return jsonResponse(map[string]any{
		"state":      sess.state,
		"qrcode":     sess.qrCode,
		"login_url":  "/v0/resource/plugins/doubao/login?state=" + url.QueryEscape(sess.state),
		"expires_at": sess.expiresAt.Format(time.RFC3339),
		"message":    sess.message,
	})
}

// handlePanelQRPoll polls a QR login session from the control panel and persists on confirmation.
func (p *Plugin) handlePanelQRPoll(req pluginapi.ManagementRequest) (any, error) {
	state := queryParam(req, "state")
	if state == "" {
		return jsonError(http.StatusBadRequest, "缺少 state 参数")
	}
	view, _, err := p.pollQRSession(p.ctx, state, true)
	if err != nil && view.Status == "error" {
		return jsonError(http.StatusBadGateway, view.Message)
	}
	return jsonResponse(view)
}

// handleStandaloneLogin renders the browser-navigable QR scan page opened by CPA's OAuth dialog.
func (p *Plugin) handleStandaloneLogin(req pluginapi.ManagementRequest) (any, error) {
	state := queryParam(req, "state")
	if queryParam(req, "format") == "json" {
		if state == "" {
			return jsonError(http.StatusBadRequest, "缺少 state 参数")
		}
		// Keep persistToHost=false when CPA's OAuth poller is running, unless hostCall is the only saver;
		// actually persisting best-effort when hostCall != nil ensures closing the CPA tab never loses the login.
		persist := p.hostCallFn() != nil
		view, _, _ := p.pollQRSession(p.ctx, state, persist)
		return jsonResponse(view)
	}

	sess := p.getQRSession(state)
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if sess == nil {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusNotFound,
			Headers:    h,
			Body:       []byte(renderStandaloneLoginHTML("", "", "登录链接不存在或已过期，请回到 CPA 管理页面重新发起登录。")),
		}, nil
	}
	sess.mu.Lock()
	qrImg := sess.qrCode
	msg := sess.message
	sess.mu.Unlock()
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers:    h,
		Body:       []byte(renderStandaloneLoginHTML(state, qrImg, msg)),
	}, nil
}

func renderStandaloneLoginHTML(state, qrImg, initialMsg string) string {
	escState := html.EscapeString(state)
	escMsg := html.EscapeString(initialMsg)
	imgBlock := `<div class="muted" style="padding:36px 12px">` + escMsg + `</div>`
	if qrImg != "" {
		imgBlock = `<img id="qr" src="` + html.EscapeString(qrImg) + `" alt="豆包扫码登录" style="width:200px;height:200px;border-radius:12px;background:#fff;padding:10px;display:block;margin:0 auto">`
	}
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>豆包扫码登录</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:radial-gradient(800px 360px at 50% -10%,rgba(79,140,255,.18),transparent 60%),#0b0f16;color:#e8eefc;font:14px/1.6 "Segoe UI","Microsoft YaHei",system-ui}
.box{width:360px;max-width:92vw;background:linear-gradient(180deg,#141b2b,#0f1420);border:1px solid #243047;border-radius:16px;padding:24px 20px;text-align:center}
h1{font-size:18px;margin:0 0 6px}
.muted{color:#8b96ab;font-size:13px}
.status{margin-top:16px;padding:8px 12px;border-radius:10px;background:#0d121b;border:1px solid #243047;font-size:13px}
.ok{color:#34d399;border-color:rgba(52,211,153,.45)}
.warn{color:#fbbf24;border-color:rgba(251,191,36,.45)}
.bad{color:#f87171;border-color:rgba(248,113,113,.45)}
a.btn{display:inline-block;margin-top:14px;color:#fff;background:#4f8cff;text-decoration:none;padding:8px 16px;border-radius:9px;font-size:13px}
</style></head><body><div class="box">
<h1>豆包扫码登录</h1>
<div class="muted" style="margin-bottom:16px">打开手机 <b>豆包 App</b> 或 <b>抖音 App</b> 扫一扫</div>
` + imgBlock + `
<div id="st" class="status">` + escMsg + `</div>
<div id="done" style="display:none"><a class="btn" href="/v0/resource/plugins/doubao/panel">前往豆包签到面板</a></div>
</div>
<script>
const state=` + strconv.Quote(escState) + `;
if(state){
  const st=document.getElementById('st');
  const timer=setInterval(async()=>{
    try{
      const r=await fetch('/v0/resource/plugins/doubao/login?format=json&state='+encodeURIComponent(state),{cache:'no-store'});
      const d=await r.json();
      if(!d) return;
      st.textContent=d.message||d.status;
      if(d.status==='scanned'){st.className='status warn';}
      else if(d.status==='confirmed'){
        st.className='status ok';
        document.getElementById('done').style.display='block';
        clearInterval(timer);
      }else if(d.status==='expired'||d.status==='error'){
        st.className='status bad';
        clearInterval(timer);
      }
    }catch(e){}
  },1500);
}
</script></body></html>`
}

func buildResourceLoginURL(baseURL, state string) string {
	rel := "/v0/resource/plugins/doubao/login?state=" + url.QueryEscape(state)
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return rel
	}
	host := u.Host
	if h, _, errSplit := net.SplitHostPort(u.Host); errSplit == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost") {
		// On cloud CPA deployments, internal callback URLs default to 127.0.0.1; a root-relative
		// path lets the browser open the login page against the actual remote CPA origin.
		return rel
	}
	return u.Scheme + "://" + u.Host + rel
}

func cookieFromJar(jar http.CookieJar, rawURL string, names ...string) string {
	if jar == nil {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	cookies := jar.Cookies(u)
	for _, want := range names {
		for _, c := range cookies {
			if c.Name == want && strings.TrimSpace(c.Value) != "" {
				return strings.TrimSpace(c.Value)
			}
		}
	}
	return ""
}

func serializeJarCookies(jar http.CookieJar, rawURLs ...string) string {
	if jar == nil {
		return ""
	}
	order := make([]string, 0, 12)
	values := map[string]string{}
	for _, raw := range rawURLs {
		for _, suffix := range []string{"/", "/chat/"} {
			u, err := url.Parse(strings.TrimRight(raw, "/") + suffix)
			if err != nil || u.Scheme == "" || u.Host == "" {
				continue
			}
			for _, c := range jar.Cookies(u) {
				if c.Name == "" || c.Value == "" {
					continue
				}
				if _, exists := values[c.Name]; !exists {
					order = append(order, c.Name)
				}
				values[c.Name] = c.Value
			}
		}
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+values[name])
	}
	return strings.Join(parts, "; ")
}

func resolveRedirectURL(baseURL, target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	base, err1 := url.Parse(baseURL)
	ref, err2 := url.Parse(target)
	if err1 != nil || err2 != nil {
		return ""
	}
	return base.ResolveReference(ref).String()
}

func extractPassportUser(raw json.RawMessage) (uid, nickname string) {
	if len(raw) == 0 {
		return "", ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return "", ""
	}
	// Unwrap nested "data" if present.
	if inner, ok := m["data"].(map[string]any); ok && len(inner) > 0 {
		m = inner
	}
	uid = firstNonEmpty(anyString(m["user_id_str"]), anyString(m["user_id"]), anyString(m["uid"]))
	nickname = firstNonEmpty(anyString(m["screen_name"]), anyString(m["name"]), anyString(m["nickname"]), anyString(m["mobile"]))
	return strings.TrimSpace(uid), strings.TrimSpace(nickname)
}

func fetchPassportAccountInfo(ctx context.Context, client *http.Client, baseURL, ua string) (uid, nickname string) {
	if client == nil {
		return "", ""
	}
	rCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	infoURL := strings.TrimRight(baseURL, "/") + "/passport/account/info/v2/?aid=" + doubaoPassportAID + "&device_platform=web"
	req, err := http.NewRequestWithContext(rCtx, http.MethodGet, infoURL, nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", strings.TrimRight(baseURL, "/")+"/chat/")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	_ = resp.Body.Close()
	return extractPassportUser(raw)
}

func anyString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t > 0 {
			return strconv.FormatInt(int64(t), 10)
		}
	case json.Number:
		return t.String()
	}
	return ""
}

func sanitizeIDPart(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return shortHash(s)
	}
	return b.String()
}

func queryParam(req pluginapi.ManagementRequest, key string) string {
	if req.Query != nil {
		if v := strings.TrimSpace(req.Query.Get(key)); v != "" {
			return v
		}
	}
	if i := strings.IndexByte(req.Path, '?'); i >= 0 {
		if q, err := url.ParseQuery(req.Path[i+1:]); err == nil {
			return strings.TrimSpace(q.Get(key))
		}
	}
	return ""
}
