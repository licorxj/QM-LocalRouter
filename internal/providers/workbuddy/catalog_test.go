package workbuddy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestListModelsCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v3/config" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"availableModels":["glm-5","text-to-image"],
			"agents":[{"name":"craft","models":["glm-5","hidden-model"]}],
			"models":[
				{"id":"glm-5","name":"GLM 5","supportsTools":true,"supportsImages":false,
				 "maxInputTokens":128000,"contextWindow":{"maxOutputTokens":4096},
				 "reasoning":{"supportedEfforts":["high","unknown"]}},
				{"id":"text-to-image","name":"Image"},
				{"id":"hidden-model","name":"Hidden","hidden":true}
			]}`))
	}))
	defer server.Close()
	t.Setenv("WB_ENDPOINT_CN", server.URL)

	items, err := ListModels(context.Background(), "cn", M{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%v", items)
	}
	item := items[0]
	if item["model_id"] != "cn/glm-5" || item["display_name"] != "GLM 5" ||
		item["context_window"] != 128000 || item["max_output_tokens"] != 4096 {
		t.Fatalf("item=%v", item)
	}
	if item["supports_tools"] != true || item["is_multimodal"] != false {
		t.Fatalf("caps=%v", item)
	}
	efforts, _ := item["reasoning_efforts"].([]string)
	if len(efforts) != 1 || efforts[0] != "high" {
		t.Fatalf("efforts=%v", efforts)
	}
	if os.Getenv("WB_ENDPOINT_CN") != server.URL {
		t.Fatal("env override lost")
	}
}
