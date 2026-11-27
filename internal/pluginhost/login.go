package pluginhost

import (
	"fmt"
	"sync"
)

var (
	loginMu sync.RWMutex
	logins  = map[string]string{}
)

func registerLogin(id, app string) {
	loginMu.Lock()
	logins[id] = app
	loginMu.Unlock()
}

func loginApplication(id string) string {
	loginMu.RLock()
	app := logins[id]
	loginMu.RUnlock()
	return app
}

func forgetLogin(id string) {
	loginMu.Lock()
	delete(logins, id)
	loginMu.Unlock()
}

// StartLogin 对应 plugin_accounts.start_login。
func StartLogin(app string) (map[string]any, error) {
	params := map[string]any{}
	if app == "claudedesktop" {
		params["next"] = ""
	}
	w, err := workerFor(app)
	if err != nil {
		return nil, err
	}
	data, err := w.call("login.start", params)
	if err != nil {
		return nil, err
	}
	obj, ok := data.(map[string]any)
	if !ok || str(obj["loginId"]) == "" {
		return nil, fmt.Errorf("login.start 未返回 loginId")
	}
	id := str(obj["loginId"])
	registerLogin(id, app)
	return map[string]any{
		"session_id": id, "login_id": id, "application": app,
		"verification_uri":     firstStr(obj["verificationUri"], obj["verification_uri"]),
		"authorize_url":        firstStr(obj["authorizationUrl"], obj["authorization_url"]),
		"expires_at":           num(obj["expiresAt"]),
		"awaiting_client_exit": app == "claudedesktop",
	}, nil
}

func firstStr(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// PollLogin 对应 plugin_accounts.poll_login。
func PollLogin(id string) map[string]any {
	app := loginApplication(id)
	if app == "" {
		return map[string]any{"status": "expired"}
	}
	w, err := workerFor(app)
	if err != nil {
		return map[string]any{"status": "failed", "error": err.Error()}
	}
	result, err := w.call("login.poll", map[string]any{"loginId": id})
	if err != nil {
		return map[string]any{"status": "failed", "error": err.Error()}
	}
	if app == "claudedesktop" {
		if obj, ok := result.(map[string]any); ok {
			if account, ok := obj["account"].(map[string]any); ok {
				forgetLogin(id)
				return map[string]any{"status": "success", "account": account, "application": app,
					"cleared": obj["cleared"] == true}
			}
			return map[string]any{"status": "pending", "application": app,
				"awaiting_client_exit": obj["awaitingClientExit"] == true}
		}
		return map[string]any{"status": "pending", "application": app}
	}
	if result != nil {
		forgetLogin(id)
		account, _ := result.(map[string]any)
		return map[string]any{"status": "success", "account": account, "application": app}
	}
	return map[string]any{"status": "pending", "application": app}
}

// CancelLogin 对应 plugin_accounts.cancel_login。
func CancelLogin(id string) {
	app := loginApplication(id)
	if app != "" {
		if w, err := workerFor(app); err == nil {
			_, _ = w.call("login.cancel", map[string]any{"loginId": id})
		}
	}
	forgetLogin(id)
}

// CompleteLogin 对应 EchoBird plugin_accounts 的 login.complete（仅 claudecode）。
func CompleteLogin(id, code string) (any, error) {
	app := loginApplication(id)
	if app == "" {
		return nil, fmt.Errorf("login session not found: %s", id)
	}
	w, err := workerFor(app)
	if err != nil {
		return nil, err
	}
	result, err := w.call("login.complete", map[string]any{"loginId": id, "code": code})
	if err == nil {
		forgetLogin(id)
	}
	return result, err
}

// AccountOperation 对应 account.refresh / account.claim / account.remove。
func AccountOperation(app, operation, accountID string) (any, error) {
	w, err := workerFor(app)
	if err != nil {
		return nil, err
	}
	return w.call(operation, map[string]any{"accountId": accountID})
}
