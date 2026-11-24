// media.go 对应 Python forwarder.py 的 forward_embeddings/image/transcription/tts/video。
package forward

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/licorxj/localrouter/internal/adapter"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

var mediaHTTP = &http.Client{
	Timeout: 120 * time.Second,
	Transport: &http.Transport{
		Proxy:           nil, // Python ssl_relax trust_env=False
		DialContext:     (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true},
	},
}

func mediaKey(key *models.ApiKey) (string, error) {
	return crypto.DecryptValue(key.KeyValue)
}

func postMedia(rawURL string, body []byte, headers map[string]string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	cli := *mediaHTTP
	cli.Timeout = timeout
	return cli.Do(req)
}

func getMedia(rawURL string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return mediaHTTP.Do(req)
}

func mediaError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return fmt.Errorf("Upstream error %d: %s", resp.StatusCode, truncate(string(body), 300))
}

func jsonBody(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asMap(v any) adapter.M {
	if m, ok := v.(adapter.M); ok {
		return m
	}
	if m, ok := v.(map[string]any); ok {
		return adapter.M(m)
	}
	return nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// ForwardEmbeddings 返回与 input_texts 一一对应的向量。
func ForwardEmbeddings(provider *models.Provider, model *models.ModelRow, key *models.ApiKey, inputs []string) ([][]float64, error) {
	token, err := mediaKey(key)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	switch provider.Protocol {
	case "openai", "custom":
		body := adapter.M{"model": model.ModelID, "input": inputs}
		resp, err := postMedia(base+"/embeddings", jsonBody(body), map[string]string{
			"Authorization": "Bearer " + token, "Content-Type": "application/json",
		}, 120*time.Second)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, mediaError(resp)
		}
		var data adapter.M
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		out := [][]float64{}
		for _, raw := range asSlice(data["data"]) {
			vec := []float64{}
			for _, v := range asSlice(asMap(raw)["embedding"]) {
				if f, ok := v.(float64); ok {
					vec = append(vec, f)
				}
			}
			out = append(out, vec)
		}
		return out, nil
	case "gemini":
		requests := []any{}
		for _, text := range inputs {
			requests = append(requests, adapter.M{
				"model":   "models/" + model.ModelID,
				"content": adapter.M{"parts": adapter.S{adapter.M{"text": text}}},
			})
		}
		url := fmt.Sprintf("%s/models/%s:batchEmbedContents?key=%s", base, model.ModelID, url.QueryEscape(token))
		resp, err := postMedia(url, jsonBody(adapter.M{"requests": requests}),
			map[string]string{"Content-Type": "application/json"}, 120*time.Second)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, mediaError(resp)
		}
		var data adapter.M
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		out := [][]float64{}
		for _, raw := range asSlice(data["embeddings"]) {
			vec := []float64{}
			for _, v := range asSlice(asMap(raw)["values"]) {
				if f, ok := v.(float64); ok {
					vec = append(vec, f)
				}
			}
			out = append(out, vec)
		}
		return out, nil
	}
	return nil, fmt.Errorf("Embeddings are not supported for protocol '%s' (Claude has no embeddings API)", provider.Protocol)
}

// ForwardImage 返回上游状态码与响应体（JSON）。
func ForwardImage(provider *models.Provider, model *models.ModelRow, key *models.ApiKey, body adapter.M) (int, []byte, error) {
	token, err := mediaKey(key)
	if err != nil {
		return 0, nil, err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	upstreamBody := adapter.M{}
	for k, v := range body {
		upstreamBody[k] = v
	}
	upstreamBody["model"] = model.ModelID
	headers := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	path := "/images/generations"
	switch provider.Protocol {
	case "gemini":
		converted := adapter.OpenaiImageToGemini(upstreamBody)
		action := asString(converted["action"])
		if action == "predict" {
			path = fmt.Sprintf("/models/%s:predict?key=%s", model.ModelID, url.QueryEscape(token))
		} else {
			path = fmt.Sprintf("/models/%s:generateContent?key=%s", model.ModelID, url.QueryEscape(token))
		}
		upstreamBody = asMap(converted["body"])
		headers = map[string]string{"Content-Type": "application/json"}
	case "claude":
		return 0, nil, fmt.Errorf("Anthropic does not support image generation")
	case "openai", "custom":
	default:
		return 0, nil, fmt.Errorf("Unsupported protocol for image generation: %s", provider.Protocol)
	}
	resp, err := postMedia(base+path, jsonBody(upstreamBody), headers, 120*time.Second)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return resp.StatusCode, raw, nil
}

// ForwardTranscription 转发 multipart 音频，返回 OpenAI 风格 JSON。
func ForwardTranscription(provider *models.Provider, model *models.ModelRow, key *models.ApiKey,
	filename string, fileBytes []byte, contentType string, fields map[string]string) (adapter.M, error) {
	token, err := mediaKey(key)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	if provider.Protocol == "gemini" {
		mime := contentType
		if mime == "" {
			mime = "audio/mpeg"
		}
		prompt := fields["prompt"]
		if prompt == "" {
			prompt = "Transcribe this audio."
		}
		body := adapter.M{"contents": adapter.S{adapter.M{"parts": adapter.S{
			adapter.M{"text": prompt},
			adapter.M{"inlineData": adapter.M{"mimeType": mime, "data": base64.StdEncoding.EncodeToString(fileBytes)}},
		}}}}
		u := fmt.Sprintf("%s/models/%s:generateContent?key=%s", base, model.ModelID, url.QueryEscape(token))
		resp, err := postMedia(u, jsonBody(body), map[string]string{"Content-Type": "application/json"}, 120*time.Second)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, mediaError(resp)
		}
		var data adapter.M
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			return nil, err
		}
		text := ""
		candidates := asSlice(data["candidates"])
		if len(candidates) > 0 {
			parts := asSlice(asMap(asMap(candidates[0])["content"])["parts"])
			for _, p := range parts {
				text += asString(asMap(p)["text"])
			}
		}
		return adapter.M{"text": text}, nil
	}
	if provider.Protocol != "openai" && provider.Protocol != "custom" {
		return nil, fmt.Errorf("Audio transcription is not supported for protocol '%s'", provider.Protocol)
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	_, _ = part.Write(fileBytes)
	for k, v := range fields {
		_ = writer.WriteField(k, v)
	}
	_ = writer.WriteField("model", model.ModelID)
	_ = writer.Close()
	resp, err := postMedia(base+"/audio/transcriptions", buf.Bytes(), map[string]string{
		"Authorization": "Bearer " + token, "Content-Type": writer.FormDataContentType(),
	}, 120*time.Second)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, mediaError(resp)
	}
	var data adapter.M
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

// ForwardTTS 返回上游状态码、音频字节与 content-type。
func ForwardTTS(provider *models.Provider, model *models.ModelRow, key *models.ApiKey, body adapter.M) (int, []byte, string, error) {
	token, err := mediaKey(key)
	if err != nil {
		return 0, nil, "", err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	upstreamBody := adapter.M{}
	for k, v := range body {
		upstreamBody[k] = v
	}
	upstreamBody["model"] = model.ModelID
	switch provider.Protocol {
	case "openai", "custom":
		resp, err := postMedia(base+"/audio/speech", jsonBody(upstreamBody), map[string]string{
			"Authorization": "Bearer " + token, "Content-Type": "application/json",
		}, 120*time.Second)
		if err != nil {
			return 0, nil, "", err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
		ctype := resp.Header.Get("content-type")
		if ctype == "" {
			ctype = "audio/mpeg"
		}
		return resp.StatusCode, raw, ctype, nil
	case "gemini":
		geminiBody := adapter.OpenaiTtsToGemini(upstreamBody)
		u := fmt.Sprintf("%s/models/%s:generateContent?key=%s", base, model.ModelID, url.QueryEscape(token))
		resp, err := postMedia(u, jsonBody(geminiBody), map[string]string{"Content-Type": "application/json"}, 120*time.Second)
		if err != nil {
			return 0, nil, "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			var data adapter.M
			if json.NewDecoder(resp.Body).Decode(&data) == nil {
				audio := adapter.GeminiTtsResponseToOpenaiAudio(data)
				if len(audio) > 0 {
					return 200, audio, "audio/wav", nil
				}
			}
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, raw, "application/json", nil
	case "claude":
		return 0, nil, "", fmt.Errorf("Anthropic does not support TTS")
	}
	return 0, nil, "", fmt.Errorf("Unsupported protocol for TTS: %s", provider.Protocol)
}

// ForwardVideo 创建视频任务，返回上游状态码与 JSON 响应体。
func ForwardVideo(provider *models.Provider, model *models.ModelRow, key *models.ApiKey, body adapter.M) (int, []byte, error) {
	token, err := mediaKey(key)
	if err != nil {
		return 0, nil, err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	upstreamBody := adapter.M{}
	for k, v := range body {
		upstreamBody[k] = v
	}
	upstreamBody["model"] = model.ModelID
	path := "/videos"
	headers := map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	if provider.Protocol == "gemini" {
		normalized := adapter.OpenaiVideoRequest(upstreamBody)
		path = fmt.Sprintf("/models/%s:predict?key=%s", model.ModelID, url.QueryEscape(token))
		upstreamBody = adapter.VideoRequestToGemini(normalized)
		headers = map[string]string{"Content-Type": "application/json"}
	} else if provider.Protocol == "claude" {
		return 0, nil, fmt.Errorf("Anthropic does not support video generation")
	}
	resp, err := postMedia(base+path, jsonBody(upstreamBody), headers, 300*time.Second)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return resp.StatusCode, raw, nil
}

// ForwardVideoGet 查询视频任务状态。
func ForwardVideoGet(provider *models.Provider, key *models.ApiKey, taskID string) (int, []byte, error) {
	token, err := mediaKey(key)
	if err != nil {
		return 0, nil, err
	}
	base := strings.TrimRight(provider.BaseURL, "/")
	var resp *http.Response
	if provider.Protocol == "gemini" {
		resp, err = getMedia(fmt.Sprintf("%s/operations/%s?key=%s", base, url.PathEscape(taskID), url.QueryEscape(token)), nil)
	} else {
		resp, err = getMedia(base+"/videos/"+url.PathEscape(taskID), map[string]string{
			"Authorization": "Bearer " + token,
		})
	}
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return resp.StatusCode, raw, nil
}
