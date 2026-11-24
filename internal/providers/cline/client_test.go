package cline

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "test-token", 5*time.Second)
}

func TestClientHealth(t *testing.T) {
	for _, status := range []int{200, 503} {
		want := status == 200
		client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/models" {
				t.Errorf("path=%s", r.URL.Path)
			}
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "Mozilla/5.0 (cline2api)") {
				t.Errorf("UA=%q", r.Header.Get("User-Agent"))
			}
			w.WriteHeader(status)
		})
		got, err := client.Health(context.Background())
		if err != nil || got != want {
			t.Errorf("status=%d: health=%v err=%v", status, got, err)
		}
	}
}

func TestClientListModels(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek/deepseek-v4-flash"},{"id":"gpt-5"},{"id":"x:batch"}]}`))
		case "/ai/cline/recommended-models":
			_, _ = w.Write([]byte(`{"free":[{"id":"extra:free"},{"id":"deepseek/deepseek-v4-flash"}]}`))
		default:
			w.WriteHeader(404)
		}
	})
	models, err := client.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0]["id"] != "deepseek/deepseek-v4-flash" || models[1]["id"] != "extra:free" {
		t.Fatalf("models=%v", models)
	}
	if models[0]["owned_by"] != "cline" || models[0]["created"] != 1704067200 {
		t.Fatalf("fields=%v", models[0])
	}
}

func TestClientChatForcedStream(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer workos:test-token" {
			t.Errorf("auth=%q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("X-CLIENT-TYPE") != "cline-sdk" || r.Header.Get("X-CORE-VERSION") != "0.0.66" {
			t.Errorf("headers=%v", r.Header)
		}
		if !strings.HasPrefix(r.Header.Get("X-Task-ID"), "sess_") {
			t.Errorf("task id=%q", r.Header.Get("X-Task-ID"))
		}
		var body M
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["stream"] != true {
			t.Errorf("免费通道未强制 stream: %v", body)
		}
		if _, ok := body["max_tokens"]; ok {
			t.Errorf("max_tokens 未剥离: %v", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	})
	result, err := client.ChatCompletion(context.Background(),
		[]any{M{"role": "user", "content": "hi"}}, "cline-free/x", false, nil, "", M{"max_tokens": 99})
	if err != nil {
		t.Fatal(err)
	}
	choices, _ := result["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("choices=%v", choices)
	}
	msg := asM(asM(choices[0])["message"])
	if msg["content"] != "ok" || result["model"] != "cline-free/x" {
		t.Fatalf("result=%v", result)
	}
}

func TestClientChatJSONNormalizesReasoning(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body M
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, ok := body["stream"]; ok {
			t.Errorf("付费模型不应强制 stream: %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","choices":[{"message":{"role":"assistant","content":"a","reasoning":"r"}}],"usage":{"total_tokens":2}}`))
	})
	result, err := client.ChatCompletion(context.Background(),
		[]any{M{"role": "user", "content": "hi"}}, "gpt-5", false, nil, "", M{})
	if err != nil {
		t.Fatal(err)
	}
	msg := asM(asM(result["choices"].([]any)[0])["message"])
	if msg["reasoning_content"] != "r" {
		t.Fatalf("reasoning 未改名: %v", msg)
	}
	if _, ok := msg["reasoning"]; ok {
		t.Fatalf("reasoning 未删除: %v", msg)
	}
}

func TestClientStreamChunks(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n" +
			"data: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\ndata: [DONE]\n\n"))
	})
	got := []string{}
	err := client.StreamChunks(context.Background(),
		[]any{M{"role": "user", "content": "hi"}}, "gpt-5", nil, "", M{},
		func(chunk M) error {
			choices := chunk["choices"].([]any)
			got = append(got, asStr(asM(asM(choices[0])["delta"])["content"]))
			if chunk["model"] != "gpt-5" {
				t.Errorf("model=%v", chunk["model"])
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "") != "ab" {
		t.Fatalf("chunks=%v", got)
	}
}

func TestClientUpstreamError(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte("only available via Cline product surfaces"))
	})
	_, err := client.ChatCompletion(context.Background(),
		[]any{}, "cline-free/x", false, nil, "", M{})
	ce, ok := err.(*ClineError)
	if !ok {
		t.Fatalf("err=%T %v", err, err)
	}
	if ce.Status != 403 || ce.Code != "upstream_error" || !strings.Contains(ce.Message, "only available") {
		t.Fatalf("cline error=%+v", ce)
	}
}
