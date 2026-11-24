package opencode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const frozenTS = 1700000000

type frozenUUID struct{ n int }

func (f *frozenUUID) next() string {
	f.n++
	hex := strconv.FormatInt(int64(f.n), 16)
	hex = strings.Repeat("0", 32-len(hex)) + hex
	return hex[:8] + "-" + hex[8:12] + "-" + hex[12:16] + "-" + hex[16:20] + "-" + hex[20:32]
}

func installDeterminism() *frozenUUID {
	f := &frozenUUID{}
	nowUnix = func() int64 { return frozenTS }
	newUUID = f.next
	return f
}

type goldenCase struct {
	Name     string `json:"name"`
	Args     []any  `json:"args"`
	Expected any    `json:"expected"`
}

func loadGolden(t *testing.T, name string) []goldenCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "opencode", name+".json"))
	if err != nil {
		t.Fatalf("读取 %s: %v", name, err)
	}
	var cases []goldenCase
	if json.Unmarshal(raw, &cases) != nil {
		t.Fatalf("解析 %s 失败", name)
	}
	return cases
}

func canonical(v any) string {
	if v != nil {
		rv := reflect.ValueOf(v)
		if (rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice) && rv.IsNil() {
			return "null"
		}
	}
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		b, _ := json.Marshal(x)
		return string(b)
	case float64:
		return formatNum(x)
	case int:
		return formatNum(float64(x))
	case []any:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = canonical(it)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []M:
		arr := make([]any, len(x))
		for i, v := range x {
			arr[i] = v
		}
		return canonical(arr)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			parts[i] = string(kb) + ":" + canonical(x[k])
		}
		return "{" + strings.Join(parts, ",") + "}"
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func formatNum(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func argsToM(v any) M {
	m, _ := v.(map[string]any)
	return m
}
func argsToArr(v any) []any {
	a, _ := v.([]any)
	return a
}

func check(t *testing.T, got, want any) {
	t.Helper()
	if canonical(got) != canonical(want) {
		t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(want), canonical(got))
	}
}

func TestGoldenUnary(t *testing.T) {
	groups := map[string]func(any) any{
		"error_message":  func(a any) any { return errorMessage(a) },
		"auth_header":    func(a any) any { return AuthHeader(asStr(a)) },
		"effort":         func(a any) any { return normalizeEffort(asStr(a)) },
		"normalize_text": func(a any) any { return normalizeText(a) },
		"image_parts":    func(a any) any { return extractImageParts(a) },
		"model":          func(a any) any { return ResolveModel(asStr(a)) },
	}
	for name, fn := range groups {
		t.Run(name, func(t *testing.T) {
			for _, tc := range loadGolden(t, name) {
				t.Run(tc.Name, func(t *testing.T) {
					installDeterminism()
					check(t, fn(tc.Args[0]), tc.Expected)
				})
			}
		})
	}
}

func TestGoldenToolRegistry(t *testing.T) {
	for _, tc := range loadGolden(t, "tool_registry") {
		t.Run(tc.Name, func(t *testing.T) {
			check(t, ToolRegistry(argsToArr(tc.Args[0])), tc.Expected)
		})
	}
}

func TestGoldenToolSection(t *testing.T) {
	for _, tc := range loadGolden(t, "tool_section") {
		t.Run(tc.Name, func(t *testing.T) {
			var registry []M
			for _, raw := range argsToArr(tc.Args[0]) {
				if m := asM(raw); m != nil {
					registry = append(registry, m)
				}
			}
			check(t, ToolSystemSection(registry, asStr(tc.Args[1])), tc.Expected)
		})
	}
}

func TestGoldenParseTools(t *testing.T) {
	for _, tc := range loadGolden(t, "parse_tools") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			var registry []M
			for _, raw := range argsToArr(tc.Args[1]) {
				if m := asM(raw); m != nil {
					registry = append(registry, m)
				}
			}
			clean, calls := ParseToolCalls(asStr(tc.Args[0]), registry)
			if calls == nil {
				calls = []M{}
			}
			check(t, []any{clean, calls}, tc.Expected)
		})
	}
}

func TestGoldenBuildParts(t *testing.T) {
	for _, tc := range loadGolden(t, "build_parts") {
		t.Run(tc.Name, func(t *testing.T) {
			system, parts := BuildParts(argsToArr(tc.Args[0]))
			check(t, []any{system, parts}, tc.Expected)
		})
	}
}

func TestGoldenPoll(t *testing.T) {
	for _, tc := range loadGolden(t, "poll") {
		t.Run(tc.Name, func(t *testing.T) {
			check(t, PollSnapshot(tc.Args[0]), tc.Expected)
		})
	}
}

func TestGoldenShortID(t *testing.T) {
	f := installDeterminism()
	_ = f
	for _, tc := range loadGolden(t, "short_id") {
		t.Run(tc.Name, func(t *testing.T) {
			check(t, shortID(), tc.Expected)
		})
	}
}

var _ = uuid.NameSpaceDNS
