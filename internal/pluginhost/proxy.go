package pluginhost

import (
	"time"
)

// Proxy 通过插件引擎的 proxy 操作中继 OpenAI 请求（凭据留在引擎内）。
// 对应 Python forwarder._forward_plugin_proxy。
func Proxy(application, accountID, modelID string, body map[string]any, stream bool, timeout time.Duration) (int, string, []byte, error) {
	w, err := startWorker(application)
	if err != nil {
		return 0, "", nil, err
	}
	upstream := map[string]any{}
	for k, v := range body {
		if k == "conversation_id" || k == "_client_format" || k == "_raw_body" {
			continue
		}
		upstream[k] = v
	}
	upstream["model"] = modelID
	if stream {
		upstream["stream"] = true
	}
	params := map[string]any{
		"accountId": accountID,
		"model":     modelID,
		"body":      upstream,
	}
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return w.rawCall("proxy", params, timeout)
}
