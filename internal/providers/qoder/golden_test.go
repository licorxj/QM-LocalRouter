package qoder

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// 与录制脚本一致的冻结值。
const frozenTS = 1700000000

type frozenUUID struct{ n int }

func (f *frozenUUID) next() string {
	f.n++
	// Python uuid.UUID(int=n).hex => 32 位零填充十六进制
	return strings.ReplaceAll(pad32(f.n), "-", "")
}

func pad32(n int) string {
	s := strconv.FormatInt(int64(n), 16)
	if len(s) > 32 {
		s = s[len(s)-32:]
	}
	return strings.Repeat("0", 32-len(s)) + s
}

func installDeterminism() *frozenUUID {
	f := &frozenUUID{}
	nowUnix = func() int64 { return frozenTS }
	nowMillis = func() int64 { return frozenTS * 1000 }
	newUUIDHex = f.next
	return f
}

type goldenCase struct {
	Name     string `json:"name"`
	Args     []any  `json:"args"`
	Expected any    `json:"expected"`
}

func loadGolden(t *testing.T, name string) []goldenCase {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "qoder", name+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取黄金样本 %s 失败: %v", path, err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("解析黄金样本 %s 失败: %v", path, err)
	}
	return cases
}

// decodeBytes 把 {"bytes_base64": "..."} 还原成 []byte。
func decodeBytes(v any) any {
	if m, ok := v.(map[string]any); ok {
		if s, ok := m["bytes_base64"].(string); ok {
			b, err := base64.StdEncoding.DecodeString(s)
			if err == nil {
				return b
			}
		}
	}
	return v
}

func runCases(t *testing.T, group string, fn func(t *testing.T, args []any) any) {
	t.Helper()
	cases := loadGolden(t, group)
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			got := fn(t, tc.Args)
			want := canonical(tc.Expected)
			gotC := canonical(got)
			if gotC != want {
				t.Errorf("MISMATCH\n want: %s\n  got: %s", want, gotC)
			}
		})
	}
}

// canonical 把值归一成稳定字符串：数字按 float64 处理，map 按键排序，
// []byte 用 base64 表示。用于消除 Go/Python 数字类型与 map 顺序差异。
func canonical(v any) string {
	v = decodeBytes(v)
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
	case []byte:
		return base64.StdEncoding.EncodeToString(x)
	case float64:
		return formatNum(x)
	case int:
		return formatNum(float64(x))
	case int64:
		return formatNum(float64(x))
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = canonical(item)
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
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice {
			parts := make([]string, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				parts[i] = canonical(rv.Index(i).Interface())
			}
			return "[" + strings.Join(parts, ",") + "]"
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func formatNum(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func argStr(args []any, i int) string {
	s, _ := args[i].(string)
	return s
}
func argMap(args []any, i int) M {
	m, _ := args[i].(map[string]any)
	return M(m)
}

func TestGoldenSwap(t *testing.T) {
	runCases(t, "swap", func(t *testing.T, args []any) any {
		return swap(argStr(args, 0))
	})
}

func TestGoldenEncode(t *testing.T) {
	runCases(t, "encode", func(t *testing.T, args []any) any {
		return Encode(argStr(args, 0))
	})
}

func TestGoldenPKCS7(t *testing.T) {
	runCases(t, "pkcs7", func(t *testing.T, args []any) any {
		decoded := decodeBytes(args[0])
		b, ok := decoded.([]byte)
		if !ok {
			t.Fatalf("arg not bytes: %T", args[0])
		}
		return pkcs7Pad(b)
	})
}

// CodecHeaders 里 RSA-PKCS1v15 用随机 padding，cosy-key 与依赖它的 md5 签名
// 本身每次都不同（Python 侧录制时也是随机值），无法逐字节对照。这里验证：
//  1. 所有静态字段（含 cosy-date、machineos）逐字节一致
//  2. authorization 的 payload 段（含 AES 加密的 info）逐字节一致
//  3. 签名自洽：用实际发出的 payload/cosy-key/cosy-date/body/path 重算 md5
func TestGoldenCodecHeaders(t *testing.T) {
	for _, tc := range loadGolden(t, "codec_headers") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			cred := argMap(tc.Args, 0)
			path, body := argStr(tc.Args, 1), argStr(tc.Args, 2)
			cosy, ide := argStr(tc.Args, 3), argStr(tc.Args, 4)
			got, err := CodecHeaders(cred, path, body, cosy, ide)
			if err != nil {
				t.Fatalf("CodecHeaders error: %v", err)
			}
			want := tc.Expected.(map[string]any)

			// 1. 静态字段逐字节对照（排除随机字段）
			for _, k := range []string{
				"accept", "accept-encoding", "content-type",
				"cosy-business-product", "cosy-business-type", "cosy-clientip",
				"cosy-clienttype", "cosy-data-policy", "cosy-date", "cosy-machineid",
				"cosy-machineos", "cosy-machinetoken", "cosy-machinetype",
				"cosy-scene", "cosy-user", "cosy-version", "login-version",
			} {
				if canonical(got[k]) != canonical(want[k]) {
					t.Errorf("field %s MISMATCH\n want: %s\n  got: %s", k, canonical(want[k]), canonical(got[k]))
				}
			}

			// 2. authorization payload 段（AES info 的 base64）逐字节一致
			gotAuth, _ := got["authorization"].(string)
			wantAuth, _ := want["authorization"].(string)
			gotPayload := strings.Split(strings.TrimPrefix(gotAuth, "Bearer COSY."), ".")
			wantPayload := strings.Split(strings.TrimPrefix(wantAuth, "Bearer COSY."), ".")
			if len(gotPayload) != 2 || len(wantPayload) != 2 {
				t.Fatalf("authorization 格式异常: got=%q want=%q", gotAuth, wantAuth)
			}
			if gotPayload[0] != wantPayload[0] {
				t.Errorf("authorization payload MISMATCH (AES info 不一致)\n want: %s\n  got: %s",
					wantPayload[0], gotPayload[0])
			}

			// 3. 签名自洽（用实际发出的字段重算）
			wrapped, _ := got["cosy-key"].(string)
			date, _ := got["cosy-date"].(string)
			clean := path
			if i := strings.IndexByte(clean, '?'); i >= 0 {
				clean = clean[:i]
			}
			if strings.HasPrefix(clean, "/algo") {
				clean = strings.TrimPrefix(clean, "/algo")
			}
			signInput := gotPayload[0] + "\n" + wrapped + "\n" + date + "\n" + body + "\n" + clean
			sig := fmt.Sprintf("%x", md5.Sum([]byte(signInput)))
			if sig != gotPayload[1] {
				t.Errorf("签名不自洽: recomputed=%s, authorization=%s", sig, gotPayload[1])
			}
		})
	}
}

func TestGoldenPrepareRequest(t *testing.T) {
	runCases(t, "prepare_request", func(t *testing.T, args []any) any {
		body, row := argMap(args, 0), argMap(args, 1)
		req, err := PrepareRequest(body, row)
		if err != nil {
			t.Fatalf("PrepareRequest error: %v", err)
		}
		return req
	})
}

func TestGoldenClassify(t *testing.T) {
	runCases(t, "classify", func(t *testing.T, args []any) any {
		status := toInt(args[0])
		msg, code := argStr(args, 1), argStr(args, 2)
		e := ClassifyInnerError(status, msg, code)
		if e == nil {
			return nil
		}
		return M{"status": e.Status, "message": e.Message, "login_required": e.LoginRequired}
	})
}

func TestGoldenQueueInfo(t *testing.T) {
	runCases(t, "queue_info", func(t *testing.T, args []any) any {
		info, ok := QueueInfo(argStr(args, 0))
		if !ok {
			return nil
		}
		return info
	})
}

func TestGoldenUnpack(t *testing.T) {
	// 解包错误要走 QoderError；成功走 RespEnvelope。
	for _, tc := range loadGolden(t, "unpack") {
		t.Run(tc.Name, func(t *testing.T) {
			installDeterminism()
			status := toInt(tc.Args[0])
			contentStr := argStr(tc.Args, 1)
			ctype := argStr(tc.Args, 2)
			out, err := UnpackEnvelope(status, []byte(contentStr), ctype)
			exp := tc.Expected.(map[string]any)
			if _, isErr := exp["error"]; isErr {
				if err == nil {
					t.Fatalf("expected error, got none: %+v", out)
				}
				qe, ok := err.(*QoderError)
				if !ok {
					t.Fatalf("expected QoderError, got %T: %v", err, err)
				}
				ew := exp["error"].(map[string]any)
				got := M{"status": qe.Status, "message": qe.Message, "login_required": qe.LoginRequired}
				if canonical(got) != canonical(ew) {
					t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(ew), canonical(got))
				}
			} else {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				// expected.ok 是 [status, ctype, {"bytes_base64":...}]
				okArr := exp["ok"].([]any)
				want := M{"status": toInt(okArr[0]), "content_type": okArr[1], "body": decodeBytes(okArr[2])}
				got := M{"status": out.Status, "content_type": out.ContentType, "body": out.Body}
				if canonical(got) != canonical(want) {
					t.Errorf("MISMATCH\n want: %s\n  got: %s", canonical(want), canonical(got))
				}
			}
		})
	}
}

func TestGoldenCredsMap(t *testing.T) {
	runCases(t, "creds_map", func(t *testing.T, args []any) any {
		return CredsFromEchoBird(argMap(args, 0))
	})
}

// 保证 time/rune 包被使用（避免 lint 误报在精简构建下的未使用告警）。
var _ = time.Now
var _ = utf8.RuneCountInString
