package cline

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const frozenTS = 1700000000

type frozenID struct{ n int }

func (f *frozenID) next() string {
	f.n++
	hex32 := fmt.Sprintf("%032x", f.n)
	return hex32[:12]
}

func installDeterminism() {
	nowUnix = func() int64 { return frozenTS }
	newShortID = (&frozenID{}).next
}

type goldenCase struct {
	Name     string `json:"name"`
	Args     []any  `json:"args"`
	Expected any    `json:"expected"`
}

func loadGolden(t *testing.T, name string) []goldenCase {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "cline", name+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取黄金样本 %s: %v", path, err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("解析黄金样本 %s 失败: %v", path, err)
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
	case int64:
		return formatNum(float64(x))
	case []any:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = canonical(it)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []M:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = canonical(it)
		}
		return "[" + strings.Join(parts, ",") + "]"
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

func runGroup(t *testing.T, name string, fn func([]any) any) {
	t.Helper()
	cases := loadGolden(t, name)
	installDeterminism()
	for _, c := range cases {
		got := canonical(fn(c.Args))
		want := canonical(c.Expected)
		if got != want {
			t.Errorf("%s/%s 不一致:\n got=%s\nwant=%s", name, c.Name, got, want)
		}
	}
}

func argStr(args []any, i int) string {
	if i >= len(args) {
		return ""
	}
	s, _ := args[i].(string)
	return s
}

func argBool(args []any, i int) bool {
	if i >= len(args) {
		return false
	}
	b, _ := args[i].(bool)
	return b
}

func argM(args []any, i int) M {
	if i >= len(args) {
		return M{}
	}
	return asM(args[i])
}

func argTemp(args []any, i int) *float64 {
	if i >= len(args) || args[i] == nil {
		return nil
	}
	switch v := args[i].(type) {
	case float64:
		return &v
	case int:
		f := float64(v)
		return &f
	}
	return nil
}

func argLines(args []any, i int) []string {
	if i >= len(args) {
		return nil
	}
	items, ok := args[i].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func argAnySlice(args []any, i int) []any {
	if i >= len(args) {
		return []any{}
	}
	if items, ok := args[i].([]any); ok {
		return items
	}
	return []any{}
}

func TestGoldenIDs(t *testing.T) {
	cases := loadGolden(t, "ids")
	installDeterminism()
	for _, c := range cases {
		var got any
		if c.Name == "short" {
			got = ShortID()
		} else {
			got = SessionID()
		}
		if canonical(got) != canonical(c.Expected) {
			t.Errorf("ids/%s: got=%s want=%s", c.Name, canonical(got), canonical(c.Expected))
		}
	}
}

func TestGoldenUnwrap(t *testing.T) {
	runGroup(t, "unwrap", func(a []any) any { return Unwrap(a[0]) })
}

func TestGoldenHeaders(t *testing.T) {
	runGroup(t, "headers", func(a []any) any { return Headers(argStr(a, 0), argStr(a, 1)) })
}

func TestGoldenForceStream(t *testing.T) {
	runGroup(t, "force_stream", func(a []any) any { return ForceStream(argStr(a, 0), argBool(a, 1)) })
}

func TestGoldenBuildBody(t *testing.T) {
	runGroup(t, "build_body", func(a []any) any {
		return BuildBody(argAnySlice(a, 0), argStr(a, 1), argBool(a, 2),
			argTemp(a, 3), argStr(a, 4), argM(a, 5))
	})
}

func TestGoldenFilterModels(t *testing.T) {
	runGroup(t, "filter_models", func(a []any) any { return FilterModels(a[0], a[1]) })
}

func TestGoldenNormalize(t *testing.T) {
	runGroup(t, "normalize", func(a []any) any { return NormalizeCompletion(argM(a, 0), argStr(a, 1)) })
}

func TestGoldenAggregate(t *testing.T) {
	runGroup(t, "aggregate", func(a []any) any { return AggregateSSE(argLines(a, 0), argStr(a, 1)) })
}

func TestGoldenStreamChunks(t *testing.T) {
	runGroup(t, "stream_chunks", func(a []any) any { return StreamChunkObjects(argLines(a, 0), argStr(a, 1)) })
}

func TestGoldenChat(t *testing.T) {
	runGroup(t, "chat", func(a []any) any {
		model := argStr(a, 0)
		stream := argBool(a, 1)
		_ = BuildBody([]any{}, model, stream || ForceStream(model, stream),
			argTemp(a, 2), argStr(a, 3), M{})
		if lines := argLines(a, 4); len(lines) > 0 {
			return AggregateSSE(lines, model)
		}
		return NormalizeCompletion(UnwrapAsM(a[5]), model)
	})
}

func TestGoldenHealth(t *testing.T) {
	runGroup(t, "health", func(a []any) any { return HealthOK(intNum(a[0])) })
}
