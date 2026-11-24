package zcode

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

func installDeterminism() {
	nowUnix = func() int64 { return frozenTS }
	newUUID = (&frozenUUID{}).next
}

type goldenCase struct {
	Name     string `json:"name"`
	Args     []any  `json:"args"`
	Expected any    `json:"expected"`
}

func loadGolden(t *testing.T, name string) []goldenCase {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "zcode", name+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取黄金样本 %s: %v", path, err)
	}
	var cases []goldenCase
	if json.Unmarshal(raw, &cases) != nil {
		t.Fatalf("解析黄金样本 %s 失败", path)
	}
	return cases
}

func canonical(v any) string {
	// nil map/slice（如函数返回 nil M）也应序列化成 null。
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
	// 整数值用 'f' 避免 %g 的科学计数（1799999999 -> "1799999999"）。
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func argStr(args []any, i int) string {
	s, _ := args[i].(string)
	return s
}
func argM(args []any, i int) M {
	m, _ := args[i].(map[string]any)
	return M(m)
}
func argInt(args []any, i int) int {
	if args[i] == nil {
		return 0
	}
	return toInt(args[i])
}

func runUnaryStr(t *testing.T, group string, fn func(string) any) {
	for _, tc := range loadGolden(t, group) {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := canonical(fn(argStr(tc.Args, 0)))
			want := canonical(tc.Expected)
			if got != want {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", want, got)
			}
		})
	}
}

func TestGoldenJWTSub(t *testing.T)  { runUnaryStr(t, "jwt_sub", func(s string) any { return jwtSub(s) }) }
func TestGoldenJWTExp(t *testing.T)  { runUnaryStr(t, "jwt_exp", func(s string) any { return jwtExp(s) }) }
func TestGoldenDeviceMid(t *testing.T) {
	runUnaryStr(t, "device_mid", func(s string) any { return deviceMid(s) })
}
func TestGoldenSessionID(t *testing.T) {
	runUnaryStr(t, "session_id", func(s string) any { return sessionID(s) })
}
func TestGoldenMapModel(t *testing.T) {
	runUnaryStr(t, "map_model", func(s string) any { return mapModel(s) })
}
func TestGoldenPeekCode(t *testing.T) {
	for _, tc := range loadGolden(t, "peek_code") {
		t.Run(tc.Name, func(t *testing.T) {
			got := PeekJSONCode(argStr(tc.Args, 0))
			var v any
			if got != nil {
				v = *got
			}
			if canonical(v) != canonical(tc.Expected) {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(tc.Expected), canonical(v))
			}
		})
	}
}

func TestGoldenChatHeaders(t *testing.T) {
	for _, tc := range loadGolden(t, "chat_headers") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			jwt := argStr(tc.Args, 0)
			mid, qid, trid, rid := argStr(tc.Args, 1), argStr(tc.Args, 2), argStr(tc.Args, 3), argStr(tc.Args, 4)
			got := canonical(ChatHeaders(jwt, mid, qid, trid, rid))
			want := canonical(tc.Expected)
			if got != want {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", want, got)
			}
		})
	}
}

func TestGoldenO2A(t *testing.T) {
	for _, tc := range loadGolden(t, "o2a") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := canonical(OpenAIToAnthropic(argM(tc.Args, 0)))
			want := canonical(tc.Expected)
			if got != want {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", want, got)
			}
		})
	}
}

func TestGoldenNormalize(t *testing.T) {
	for _, tc := range loadGolden(t, "normalize") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := canonical(NormalizeBody(argM(tc.Args, 0), argStr(tc.Args, 1)))
			want := canonical(tc.Expected)
			if got != want {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", want, got)
			}
		})
	}
}

func TestGoldenMapError(t *testing.T) {
	for _, tc := range loadGolden(t, "map_error") {
		t.Run(tc.Name, func(t *testing.T) {
			var code *int
			if tc.Args[1] != nil {
				n := toInt(tc.Args[1])
				code = &n
			}
			var retry *int
			if tc.Args[3] != nil {
				n := toInt(tc.Args[3])
				retry = &n
			}
			e := MapError(argInt(tc.Args, 0), code, argStr(tc.Args, 2), retry)
			var retryOut any
			if e.RetryAfter != nil {
				retryOut = float64(*e.RetryAfter)
			}
			got := M{"status": e.Status, "message": e.Message, "code": e.Code, "retry_after": retryOut}
			if canonical(got) != canonical(tc.Expected) {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(tc.Expected), canonical(got))
			}
		})
	}
}

func TestGoldenUsage(t *testing.T) {
	for _, tc := range loadGolden(t, "usage") {
		t.Run(tc.Name, func(t *testing.T) {
			got := usageFrom(argM(tc.Args, 0))
			if canonical(got) != canonical(tc.Expected) {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(tc.Expected), canonical(got))
			}
		})
	}
}

func TestGoldenAnthEvent(t *testing.T) {
	for _, tc := range loadGolden(t, "anth_event") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := AnthEventToOpenAI(argStr(tc.Args, 0), argM(tc.Args, 1), argStr(tc.Args, 2), argStr(tc.Args, 3))
			if canonical(got) != canonical(tc.Expected) {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(tc.Expected), canonical(got))
			}
		})
	}
}

func TestGoldenAnthMessage(t *testing.T) {
	for _, tc := range loadGolden(t, "anth_message") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := AnthropicMessageToOpenAI(argM(tc.Args, 0), argStr(tc.Args, 1))
			if canonical(got) != canonical(tc.Expected) {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(tc.Expected), canonical(got))
			}
		})
	}
}

// 确保 uuid 包的引用（frozen 值格式对照用）在裁剪构建下不产生未使用告警。
var _ = uuid.NameSpaceDNS
var _ = fmt.Sprintf
