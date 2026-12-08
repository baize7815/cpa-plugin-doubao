package doubao

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"cpa-plugin-doubao/internal/pluginabi"
	"cpa-plugin-doubao/internal/pluginapi"
)

// Version is the plugin release version.
const (
	Version        = "0.1.0"
	DefaultLogoURL = "https://raw.githubusercontent.com/baize7815/cpa-plugin-doubao/main/assets/icon.png"
)

// HostCallFunc is the C-ABI host callback, injected by cmd/doubao-plugin.
type HostCallFunc func(method string, payload []byte) ([]byte, error)

type rpcRegistration struct {
	SchemaVersion uint32             `json:"schema_version"`
	Metadata      pluginapi.Metadata `json:"metadata"`
	Capabilities  rpcCapabilities    `json:"capabilities"`
}

type rpcCapabilities struct {
	AuthProvider  bool `json:"auth_provider"`
	ManagementAPI bool `json:"management_api"`
	QuotaProvider bool `json:"quota_provider"`
}

type rpcIdentifierResponse struct {
	Identifier          string                        `json:"identifier"`
	Identifiers         []string                      `json:"identifiers,omitempty"`
	CredentialProviders []string                      `json:"credential_providers,omitempty"`
	Entries             []pluginapi.AuthProviderEntry `json:"entries,omitempty"`
}

// Plugin is the plugin runtime: config, scheduler, persisted state and host callbacks.
type Plugin struct {
	mu       sync.RWMutex
	ctx      context.Context
	cancel   context.CancelFunc
	config   PluginConfig
	hostCall HostCallFunc
	state    *stateStore
	sched    *scheduler
	client   *http.Client
	started  bool
}

// NewPlugin builds a plugin instance bound to the host callback.
func NewPlugin(hostCall HostCallFunc) *Plugin {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Plugin{
		ctx:      ctx,
		cancel:   cancel,
		config:   DefaultPluginConfig(),
		hostCall: hostCall,
		client:   &http.Client{Timeout: 30 * time.Second},
	}
	p.state = newStateStore(p.config.statePath())
	p.sched = newScheduler(p)
	return p
}

// SetHostCall rebinds the host callback.
func (p *Plugin) SetHostCall(fn HostCallFunc) {
	p.mu.Lock()
	p.hostCall = fn
	p.mu.Unlock()
}

func (p *Plugin) hostCallFn() HostCallFunc {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.hostCall
}

func (p *Plugin) httpClient() *http.Client {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.client
}

// Config returns the active configuration.
func (p *Plugin) Config() PluginConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.config
}

// callHost marshals a request and forwards it to the host.
func (p *Plugin) callHost(method string, req any) ([]byte, error) {
	fn := p.hostCallFn()
	if fn == nil {
		return nil, errHostUnavailable
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return fn(method, payload)
}

// HandleMethod dispatches one plugin RPC.
func (p *Plugin) HandleMethod(method string, raw []byte) (any, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		return p.handleRegister(raw)
	case pluginabi.MethodPluginQuiesce:
		return map[string]any{"quiesced": true}, nil
	case pluginabi.MethodPluginShutdown:
		p.cancel()
		return map[string]any{"shutdown": true}, nil

	case pluginabi.MethodAuthIdentifier:
		return rpcIdentifierResponse{
			Identifier:          ProviderID,
			Identifiers:         []string{ProviderID},
			CredentialProviders: []string{ProviderID},
			Entries:             []pluginapi.AuthProviderEntry{{Identifier: ProviderID, Name: "豆包", Logo: DefaultLogoURL}},
		}, nil
	case pluginabi.MethodAuthParse:
		return p.handleAuthParse(raw)
	case pluginabi.MethodAuthRefresh:
		return p.handleAuthRefresh(raw)
	case pluginabi.MethodAuthLoginStart:
		// Doubao has no OAuth device flow: accounts are added by pasting a cookie in the panel.
		return nil, pluginabi.NewError("unsupported", "豆包不支持 OAuth 登录，请在插件面板中粘贴 Cookie 添加账号", http.StatusBadRequest)
	case pluginabi.MethodAuthLoginPoll:
		return pluginapi.AuthLoginPollResponse{Status: pluginapi.AuthLoginStatusError, Message: "豆包不支持 OAuth 登录"}, nil

	case pluginabi.MethodQuotaIdentifier:
		return rpcIdentifierResponse{Identifier: ProviderID, Identifiers: []string{ProviderID}, CredentialProviders: []string{ProviderID}}, nil
	case pluginabi.MethodQuotaDescribe:
		return pluginapi.QuotaDescribeResponse{
			SupportedProviders: []string{ProviderID},
			DisplayName:        "豆包签到",
			SupportsReset:      false,
		}, nil
	case pluginabi.MethodQuotaFetch:
		return p.handleQuotaFetch(raw)

	case pluginabi.MethodManagementRegister:
		return p.handleManagementRegister(raw)
	case pluginabi.MethodManagementHandle:
		return p.handleManagementHandle(raw)

	default:
		return nil, fmt.Errorf("unsupported method: %s", method)
	}
}

// handleRegister applies host config and starts the scheduler exactly once.
func (p *Plugin) handleRegister(raw []byte) (any, error) {
	if len(raw) > 0 {
		var in struct {
			ConfigYAML []byte `json:"config_yaml"`
		}
		if err := json.Unmarshal(raw, &in); err == nil && len(in.ConfigYAML) > 0 {
			cfg := ParsePluginConfig(in.ConfigYAML)
			p.mu.Lock()
			p.config = cfg
			p.mu.Unlock()
			// State path may have moved with the config.
			p.state = newStateStore(cfg.statePath())
			p.sched = newScheduler(p)
		}
	}

	p.startSchedulerOnce()

	return rpcRegistration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             "CPA Doubao",
			Version:          Version,
			Author:           "baize7815",
			GitHubRepository: "https://github.com/baize7815/cpa-plugin-doubao",
			Logo:             DefaultLogoURL,
			ConfigFields: []pluginapi.ConfigField{
				{Name: "checkin_url", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "签到接口完整地址（抓包获取，必填）"},
				{Name: "checkin_method", Type: pluginapi.ConfigFieldTypeString, Default: "POST", Description: "签到请求方法"},
				{Name: "checkin_body", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "签到请求体，原样发送"},
				{Name: "extra_headers", Type: pluginapi.ConfigFieldTypeString, Default: "{}", Description: "额外请求头，JSON 对象，例如 {\"x-csrf-token\":\"...\"}"},
				{Name: "user_agent", Type: pluginapi.ConfigFieldTypeString, Default: DefaultUserAgent, Description: "User-Agent；必须含 SamanthaDoubao 否则会被活动页拦截"},
				{Name: "referer", Type: pluginapi.ConfigFieldTypeString, Default: "https://www.doubao.com/", Description: "Referer 请求头"},
				{Name: "timeout_seconds", Type: pluginapi.ConfigFieldTypeInteger, Default: 20, Description: "单次签到请求超时（秒）"},
				{Name: "retry", Type: pluginapi.ConfigFieldTypeInteger, Default: 3, Description: "网络失败重试次数"},
				{Name: "retry_backoff_seconds", Type: pluginapi.ConfigFieldTypeInteger, Default: 3, Description: "重试退避基数（秒）"},
				{Name: "success_keywords", Type: pluginapi.ConfigFieldTypeString, Default: "签到成功,领取成功,签到完成,success", Description: "判定签到成功的关键词"},
				{Name: "already_keywords", Type: pluginapi.ConfigFieldTypeString, Default: "已签到,已经签到,今日已领,重复签到,already", Description: "判定今日已签到的关键词（优先于成功关键词）"},
				{Name: "auth_keywords", Type: pluginapi.ConfigFieldTypeString, Default: "未登录,登录已过期,unauthorized,401,403", Description: "判定登录态失效的关键词"},
				{Name: "risk_keywords", Type: pluginapi.ConfigFieldTypeString, Default: "风控,验证,captcha,risk,verify,频繁", Description: "判定疑似风控的关键词"},
				{Name: "auto_checkin_enabled", Type: pluginapi.ConfigFieldTypeBoolean, Default: true, Description: "是否开启每日自动签到"},
				{Name: "auto_checkin_time", Type: pluginapi.ConfigFieldTypeString, Default: "09:00", Description: "每日基准时间（宿主本地时间 HH:MM），实际执行在 ±窗口内随机错峰"},
				{Name: "checkin_window_hours", Type: pluginapi.ConfigFieldTypeInteger, Default: 3, Description: "基准时间两侧的随机窗口小时数"},
				{Name: "state_dir", Type: pluginapi.ConfigFieldTypeString, Default: "data/doubao", Description: "签到状态文件目录（相对 CPA 工作目录）"},
			},
		},
		Capabilities: rpcCapabilities{
			AuthProvider:  true,
			ManagementAPI: true,
			QuotaProvider: true,
		},
	}, nil
}

func (p *Plugin) startSchedulerOnce() {
	p.mu.Lock()
	already := p.started
	p.started = true
	ctx := p.ctx
	p.mu.Unlock()
	if already {
		return
	}
	go p.sched.start(ctx)
}

// handleAuthParse recognises Doubao credential files in the host's oauth directory.
func (p *Plugin) handleAuthParse(raw []byte) (any, error) {
	var req pluginapi.AuthParseRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode auth.parse: %w", err)
	}
	cred, handled := parseCredential(req.RawJSON, p.Config())
	if !handled {
		return pluginapi.AuthParseResponse{Handled: false}, nil
	}
	fileName := req.FileName
	if fileName == "" {
		fileName = cred.AccountID + ".json"
	}
	return pluginapi.AuthParseResponse{
		Handled: true,
		Auth: pluginapi.AuthData{
			Provider:    ProviderID,
			ID:          cred.AccountID,
			FileName:    fileName,
			Label:       cred.Label,
			StorageJSON: req.RawJSON,
			Metadata:    map[string]any{"label": cred.Label, "note": cred.Note, "uid": cred.UID},
			Attributes:  map[string]string{"auth_provider": ProviderID},
			// Cookies do not refresh; ask the host not to poll us frequently.
			NextRefreshAfter: time.Now().Add(24 * time.Hour),
		},
	}, nil
}

// handleAuthRefresh keeps the credential as-is: a cookie cannot be renewed without the client.
func (p *Plugin) handleAuthRefresh(raw []byte) (any, error) {
	var req pluginapi.AuthRefreshRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode auth.refresh: %w", err)
	}
	cred, handled := parseCredential(req.StorageJSON, p.Config())
	label := "豆包账号"
	if handled {
		label = cred.Label
	}
	next := time.Now().Add(24 * time.Hour)
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:         ProviderID,
			ID:               req.AuthID,
			Label:            label,
			StorageJSON:      req.StorageJSON,
			Metadata:         req.Metadata,
			Attributes:       map[string]string{"auth_provider": ProviderID},
			NextRefreshAfter: next,
		},
		NextRefreshAfter: next,
	}, nil
}

// handleQuotaFetch reports check-in status as quota-like metrics so the CPA UI shows something
// useful. The activity quota itself is only visible inside the Doubao client.
func (p *Plugin) handleQuotaFetch(raw []byte) (any, error) {
	var req pluginapi.QuotaFetchRequest
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req)
	}
	accountID := req.AuthID
	cred, handled := parseCredential(req.StorageJSON, p.Config())
	if handled && accountID == "" {
		accountID = cred.AccountID
	}
	st := p.state.get(accountID)
	today := dayKey(time.Now())

	statusText := "今日未签到"
	if st.doneToday(today) {
		statusText = "今日已签到"
	}
	metrics := []pluginapi.QuotaMetric{
		{Key: "streak", Label: "连续签到天数", Value: float64(st.Streak), Unit: "天", Format: "number"},
	}
	if st.LastAmount > 0 {
		metrics = append(metrics, pluginapi.QuotaMetric{Key: "last_amount", Label: "最近领取额度", Value: float64(st.LastAmount), Unit: "额度", Format: "number"})
	}
	groups := []pluginapi.QuotaGroup{{
		DisplayName: "每日签到",
		Buckets: []pluginapi.QuotaBucket{{
			Window:            "天天领额度",
			RemainingFraction: boolFraction(st.doneToday(today)),
			Description:       statusText + firstNonEmpty2(st.LastMessage),
		}},
	}}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: "豆包电脑版", TierName: "活动额度"},
		Summary:      metrics,
		Groups:       groups,
	}, nil
}

func boolFraction(done bool) float64 {
	if done {
		return 0
	}
	return 1
}

func firstNonEmpty2(message string) string {
	if message == "" {
		return ""
	}
	return " · " + message
}
