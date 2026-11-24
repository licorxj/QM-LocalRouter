package knownmodels

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestGoldenMatchesPython 对照 Python known_models.py 导出的 88 条黄金数据，
// 逐条验证 infer_model_types / primary_model_type / infer_model_capabilities。
func TestGoldenMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("testdata.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ID          string `json:"id"`
		Types       []string `json:"types"`
		Primary     string `json:"primary"`
		Caps        Capabilities `json:"caps"`
		Multimodal  bool   `json:"multimodal"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		types := InferModelTypes(tc.ID, nil)
		if !reflect.DeepEqual(types, tc.Types) {
			t.Errorf("%s: types = %v, want %v", tc.ID, types, tc.Types)
		}
		if got := PrimaryModelType(types); got != tc.Primary {
			t.Errorf("%s: primary = %q, want %q", tc.ID, got, tc.Primary)
		}
		caps := InferModelCapabilities(tc.ID, nil, false)
		if caps != tc.Caps {
			t.Errorf("%s: caps = %+v, want %+v", tc.ID, caps, tc.Caps)
		}
	}
}

func TestGetKnownModelParamsPartial(t *testing.T) {
	// 对齐 Python: 精确命中库内条目
	if p, ok := GetKnownModelParams("deepseek-v4-flash-0324"); !ok || p.DisplayName != "DeepSeek V4 Flash 0324" {
		t.Fatalf("exact match failed: %+v, ok=%v", p, ok)
	}
	// 未收录的变体走前缀命中
	if p, ok := GetKnownModelParams("deepseek-v4-flash-9999"); !ok || p.DisplayName != "DeepSeek V4 Flash" {
		t.Fatalf("partial match failed: %+v, ok=%v", p, ok)
	}
	if _, ok := GetKnownModelParams("totally-unknown"); ok {
		t.Fatal("unknown model should not match")
	}
}
