package pluginhost

// Models 调用插件引擎的 models operation，拉取该账号的模型目录。
// 对应 Python account_routing._sync_plugin_models：params 为 {"accountId": ...}，
// 引擎返回模型 id 字符串数组。
func Models(app, accountID string) ([]string, error) {
	w, err := workerFor(app)
	if err != nil {
		return nil, err
	}
	data, err := w.call("models", map[string]any{"accountId": accountID})
	if err != nil {
		return nil, err
	}
	return modelIDsFrom(data), nil
}

func modelIDsFrom(data any) []string {
	rows, ok := data.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(rows))
	seen := map[string]bool{}
	for _, raw := range rows {
		id := ""
		switch v := raw.(type) {
		case string:
			id = v
		case map[string]any:
			for _, key := range []string{"id", "model_id", "modelId", "key"} {
				if s, ok := v[key].(string); ok && s != "" {
					id = s
					break
				}
			}
		}
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
