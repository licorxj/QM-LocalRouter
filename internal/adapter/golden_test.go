package adapter

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// 与 Python 黄金样本录制一致的确定性替身：time=1700000000，uuid4 从 int=1 递增。
func testDeterministicSetup() {
	nowUnix = func() int64 { return 1700000000 }
	n := 0
	newUUIDHex = func() string {
		n++
		return fmt.Sprintf("%032x", n)
	}
}

type goldenCase struct {
	Function string `json:"function"`
	CaseName string `json:"case_name"`
	Input    []any  `json:"input"`
	Output   any    `json:"output"`
}

func normalizeNumbers(v any) any {
	if v == nil { return nil }
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice, reflect.Ptr:
		if rv.IsNil() { return nil }
	}
	switch x := v.(type) {
	case string:
		return normalizeEmbeddedNumbers(x)
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalizeNumbers(e)
		}
		return out
	case []M:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalizeNumbers(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = normalizeNumbers(e)
		}
		return out
	}
	return v
}

// normalizeSSE 把 SSE 字符串里 "data: " 后的 JSON 解析并重排，消除 key 顺序差异。
func normalizeSSE(v any) any {
	switch x := v.(type) {
	case string:
		// 纯 JSON 行（Gemini 流式）：整行解析重排
		if !strings.Contains(x, "data: ") {
			trimmed := strings.TrimSuffix(x, "\n")
			if strings.HasPrefix(trimmed, "{") {
				var obj any
				if json.Unmarshal([]byte(trimmed), &obj) == nil {
					return pyDumps(obj) + "\n"
				}
			}
			return x
		}
		lines := strings.Split(x, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "data: ") {
				payload := strings.TrimPrefix(line, "data: ")
				if payload == "" || payload == "[DONE]" {
					continue
				}
				var obj any
				if json.Unmarshal([]byte(payload), &obj) == nil {
					lines[i] = "data: " + pyDumps(obj)
				}
			}
		}
		return strings.Join(lines, "\n")
	case map[string]any:
		return x
	}
	return v
}

func canonicalJSON(v any) string { return pyDumps(normalizeNumbers(normalizeSSE(v))) }

func callFunction(t *testing.T, name string, args []any) any {
	getM := func(i int) M {
		if i >= len(args) {
			t.Fatalf("%s: missing arg %d", name, i)
		}
		b, _ := json.Marshal(args[i])
		var m M
		json.Unmarshal(b, &m)
		return m
	}
	getS := func(i int) string {
		if i >= len(args) {
			t.Fatalf("%s: missing arg %d", name, i)
		}
		s, _ := args[i].(string)
		return s
	}
	switch name {
	case "openai_to_claude":
		a, b := OpenaiToClaude(getM(0))
		return []any{a, b}
	case "openai_to_gemini":
		a, b := OpenaiToGemini(getM(0))
		return []any{a, b}
	case "claude_stream_chunk_to_openai":
		return ClaudeStreamChunkToOpenai(getM(0), getS(1), getS(2))
	case "gemini_stream_chunk_to_openai":
		return GeminiStreamChunkToOpenai(getM(0), getS(1), getS(2))
	case "openai_response_to_openai":
		return OpenaiResponseToOpenai(getM(0), getS(1))
	case "claude_response_to_openai":
		return ClaudeResponseToOpenai(getM(0), getS(1))
	case "gemini_response_to_openai":
		return GeminiResponseToOpenai(getM(0), getS(1))
	case "openai_to_claude_response":
		return OpenaiToClaudeResponse(getM(0))
	case "openai_to_gemini_response":
		return OpenaiToGeminiResponse(getM(0))
	case "convert_openai_stream_to_claude_chunks":
		var state M
		if len(args) > 2 && args[2] != nil {
			b, _ := json.Marshal(args[2])
			json.Unmarshal(b, &state)
		}
		return ConvertOpenaiStreamToClaudeChunks(getM(0), getS(1), state)
	case "convert_openai_stream_to_gemini_chunks":
		var state M
		if len(args) > 1 && args[1] != nil {
			b, _ := json.Marshal(args[1])
			json.Unmarshal(b, &state)
		}
		return ConvertOpenaiStreamToGeminiChunks(getM(0), state)
	case "openai_image_to_gemini":
		return OpenaiImageToGemini(getM(0))
	case "gemini_image_response_to_openai":
		prompt := ""
		if len(args) > 2 {
			prompt = getS(2)
		}
		return GeminiImageResponseToOpenai(getM(0), getS(1), prompt)
	case "imagen_response_to_openai":
		return ImagenResponseToOpenai(getM(0), getS(1))
	case "openai_tts_to_gemini":
		return OpenaiTtsToGemini(getM(0))
	case "gemini_tts_response_to_openai_audio":
		return M{"bytes_base64": stdBase64(GeminiTtsResponseToOpenaiAudio(getM(0)))}
	case "openai_video_request":
		return OpenaiVideoRequest(getM(0))
	case "video_request_to_gemini":
		return VideoRequestToGemini(getM(0))
	case "video_response_to_openai":
		taskID := ""
		if len(args) > 1 {
			taskID = getS(1)
		}
		return VideoResponseToOpenai(getM(0), taskID)
	case "chat_to_responses_request":
		return ChatToResponsesRequest(getM(0), getS(1))
	case "responses_to_chat":
		return ResponsesToChat(getM(0), getS(1))
	case "responses_request_to_chat":
		return ResponsesRequestToChat(getM(0))
	case "chat_completion_to_response":
		respID, instructions, maxTokens := "", "", 0
		if len(args) > 2 && args[2] != nil {
			respID = getS(2)
		}
		if len(args) > 3 && args[3] != nil {
			instructions = getS(3)
		}
		if len(args) > 4 && args[4] != nil {
			maxTokens = num(args[4])
		}
		return ChatCompletionToResponseWithOpts(getM(0), getS(1), respID, instructions, maxTokens)
	case "responses_stream_chunk_to_chat":
		return ResponsesStreamChunkToChat(getM(0), getS(1), getS(2))
	case "claude_request_to_chat":
		return ClaudeRequestToChat(getM(0))
	case "gemini_request_to_chat":
		return GeminiRequestToChat(getM(0), getS(1))
	}
	t.Fatalf("未知函数: %s", name)
	return nil
}

func base64Encode(b []byte) string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var out strings.Builder
	for i := 0; i < len(b); i += 3 {
		var n int
		for j := 0; j < 3 && i+j < len(b); j++ {
			n = n<<8 | int(b[i+j])
		}
		rem := len(b) - i
		if rem >= 3 {
			out.WriteByte(chars[(n>>18)&63])
			out.WriteByte(chars[(n>>12)&63])
			out.WriteByte(chars[(n>>6)&63])
			out.WriteByte(chars[n&63])
		} else if rem == 2 {
			out.WriteByte(chars[(n>>18)&63])
			out.WriteByte(chars[(n>>12)&63])
			out.WriteByte(chars[(n>>6)&63])
			out.WriteByte('=')
		} else {
			out.WriteByte(chars[(n>>18)&63])
			out.WriteByte(chars[(n>>12)&63])
			out.WriteByte('=')
			out.WriteByte('=')
		}
	}
	return out.String()
}

func TestProtocolGolden(t *testing.T) {
	testDeterministicSetup()
	files, err := filepath.Glob("../../testdata/protocol/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("未找到黄金样本: %v", err)
	}
	sort.Strings(files)
	totalCases, failed := 0, 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var cases []goldenCase
		if err := json.Unmarshal(raw, &cases); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, tc := range cases {
			totalCases++
			testDeterministicSetup()
			got := callFunction(t, tc.Function, tc.Input)
			wantStr := canonicalJSON(tc.Output)
			gotStr := canonicalJSON(got)
			if wantStr != gotStr {
				failed++
				if failed <= 20 {
					t.Errorf("[%s/%s] 输出不一致\n  want: %s\n  got:  %s",
						filepath.Base(file), tc.CaseName, truncateStr(wantStr, 600), truncateStr(gotStr, 600))
				}
			}
		}
	}
	t.Logf("黄金样本总计: %d cases, 失败: %d", totalCases, failed)
	if failed > 0 {
		t.Fatalf("%d/%d 个黄金样本不一致", failed, totalCases)
	}
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func stdBase64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// normalizeEmbeddedNumbers 把字符串内嵌 JSON 的 "key": N.0 归一为 N，
// 消除测试驱动 json.Unmarshal 把整数字面量转 float64 的保真损失。
func normalizeEmbeddedNumbers(s string) string {
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") {
		return s
	}
	var obj any
	if json.Unmarshal([]byte(s), &obj) != nil {
		return s
	}
	return pyDumps(intsToInts(obj))
}

// intsToInts 把 float64 的整数值转为 int，还原 JSON 整数字面量。
func intsToInts(v any) any {
	switch x := v.(type) {
	case float64:
		if x == float64(int64(x)) { return int64(x) }
		return x
	case []any:
		for i := range x { x[i] = intsToInts(x[i]) }
		return x
	case map[string]any:
		for k := range x { x[k] = intsToInts(x[k]) }
		return x
	}
	return v
}
