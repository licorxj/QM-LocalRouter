package forward

import (
	"testing"

	"github.com/licorxj/localrouter/internal/adapter"
)

func TestCompletionHasCompletionContent(t *testing.T) {
	empty := adapter.M{"choices": []any{adapter.M{"message": adapter.M{
		"content": nil, "reasoning": "thinking only",
	}}}}
	if completionHasCompletionContent(empty) {
		t.Fatal("reasoning-only completion must be treated as empty")
	}
	filled := adapter.M{"choices": []any{adapter.M{"message": adapter.M{"content": "hello"}}}}
	if !completionHasCompletionContent(filled) {
		t.Fatal("text completion must be accepted")
	}
	tools := adapter.M{"choices": []any{adapter.M{"message": adapter.M{
		"content": nil, "tool_calls": []any{adapter.M{"id": "1"}},
	}}}}
	if !completionHasCompletionContent(tools) {
		t.Fatal("tool call completion must be accepted")
	}
}

func TestNormalizeReasoning(t *testing.T) {
	data := adapter.M{"choices": []any{adapter.M{"message": adapter.M{"reasoning": "why"}}}}
	normalizeReasoning(data)
	msg := data["choices"].([]any)[0].(adapter.M)["message"].(adapter.M)
	if msg["reasoning_content"] != "why" {
		t.Fatalf("reasoning_content=%v", msg["reasoning_content"])
	}
}
