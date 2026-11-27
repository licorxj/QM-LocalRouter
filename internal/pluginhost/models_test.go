package pluginhost

import (
	"reflect"
	"testing"
)

func TestModelIDsFrom(t *testing.T) {
	got := modelIDsFrom([]any{
		"auto", "glm-5.2",
		map[string]any{"id": "deepseek-v4-pro"},
		map[string]any{"model_id": "k2"},
		"auto", "", nil,
	})
	want := []string{"auto", "glm-5.2", "deepseek-v4-pro", "k2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	if got := modelIDsFrom(map[string]any{}); len(got) != 0 {
		t.Fatalf("unexpected ids=%v", got)
	}
}

func TestAccountApplication(t *testing.T) {
	if got := AccountApplication(map[string]any{"edition": "workbuddyai", "id": "x"}); got != "workbuddyai" {
		t.Fatalf("edition=%q", got)
	}
	if got := AccountApplication(map[string]any{"id": "x"}); got != "" {
		t.Fatalf("empty edition=%q", got)
	}
}
