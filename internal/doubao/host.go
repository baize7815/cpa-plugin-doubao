package doubao

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// hostAuthEntry is the subset of the host's credential list entry this plugin needs.
type hostAuthEntry struct {
	ID        string `json:"id,omitempty"`
	AuthIndex string `json:"auth_index,omitempty"`
	Name      string `json:"name"`
	Type      string `json:"type,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Label     string `json:"label,omitempty"`
	Status    string `json:"status,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
}

// hostEnvelope is the common reply envelope every host callback returns.
type hostEnvelope struct {
	OK     bool `json:"ok"`
	Result struct {
		Files     []hostAuthEntry `json:"files"`
		AuthIndex string          `json:"auth_index"`
		Name      string          `json:"name"`
		Path      string          `json:"path"`
		JSON      json.RawMessage `json:"json"`
		Auth      hostAuthEntry   `json:"auth"`
	} `json:"result"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// listCredentials returns every Doubao credential the host knows about, already validated.
// It reads the live host list rather than scanning oauth/ so accounts disabled through the
// CPA UI are respected.
func (p *Plugin) listCredentials() ([]credential, error) {
	cfg := p.Config()
	call := p.hostCallFn()
	if call == nil {
		return nil, errHostUnavailable
	}
	reply, err := call("host.auth.list", []byte("{}"))
	if err != nil {
		return nil, err
	}
	var env hostEnvelope
	if err := json.Unmarshal(reply, &env); err != nil {
		return nil, err
	}
	if !env.OK {
		return nil, hostError(env)
	}
	out := make([]credential, 0, len(env.Result.Files))
	for _, entry := range env.Result.Files {
		if entry.Provider != ProviderID && entry.Type != ProviderID {
			continue
		}
		raw, err := p.authJSON(call, entry.AuthIndex)
		if err != nil || len(raw) == 0 {
			continue
		}
		cred, handled := parseCredential(raw, cfg)
		if !handled {
			continue
		}
		if cred.AccountID == "" {
			cred.AccountID = firstNonEmpty(entry.ID, entry.Name)
		}
		if entry.Disabled {
			cred.Disabled = true
		}
		if entry.Label != "" && cred.Label == "豆包账号" {
			cred.Label = entry.Label
		}
		out = append(out, cred)
	}
	return out, nil
}

// authJSON fetches one credential's stored JSON by auth index.
func (p *Plugin) authJSON(call func(string, []byte) ([]byte, error), authIndex string) ([]byte, error) {
	if strings.TrimSpace(authIndex) == "" {
		return nil, nil
	}
	req, err := json.Marshal(struct {
		AuthIndex string `json:"auth_index"`
	}{AuthIndex: authIndex})
	if err != nil {
		return nil, err
	}
	reply, err := call("host.auth.get", req)
	if err != nil {
		return nil, err
	}
	var env hostEnvelope
	if err := json.Unmarshal(reply, &env); err != nil {
		return nil, err
	}
	if !env.OK {
		return nil, hostError(env)
	}
	return env.Result.JSON, nil
}

// saveCredential asks the host to persist a credential JSON under the given file name.
func (p *Plugin) saveCredential(fileName string, raw []byte) error {
	call := p.hostCallFn()
	if call == nil {
		return errHostUnavailable
	}
	req, err := json.Marshal(struct {
		Name string          `json:"name"`
		JSON json.RawMessage `json:"json"`
	}{Name: filepath.Base(fileName), JSON: raw})
	if err != nil {
		return err
	}
	reply, err := call("host.auth.save", req)
	if err != nil {
		return err
	}
	var env hostEnvelope
	if err := json.Unmarshal(reply, &env); err != nil {
		return err
	}
	if !env.OK {
		return hostError(env)
	}
	return nil
}

// logf forwards a structured log line to the host.
func (p *Plugin) logf(level, message string, fields map[string]any) {
	call := p.hostCallFn()
	if call == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Level   string         `json:"level"`
		Message string         `json:"message"`
		Fields  map[string]any `json:"fields,omitempty"`
	}{Level: level, Message: message, Fields: fields})
	if err != nil {
		return
	}
	_, _ = call("host.log", raw)
}

func hostError(env hostEnvelope) error {
	if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
		return &hostErr{code: env.Error.Code, message: env.Error.Message}
	}
	return errHostUnavailable
}

type hostErr struct {
	code    string
	message string
}

func (e *hostErr) Error() string { return e.message }

// errHostUnavailable marks the case where the host callbacks are not wired yet.
var errHostUnavailable = &hostErr{code: "host_unavailable", message: "CPA 宿主回调不可用"}
