package routers

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/config"
	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
	"github.com/licorxj/localrouter/internal/settings"
)

func setupMediaRouter(t *testing.T) (*gin.Engine, *gorm.DB, int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	config.DATA_DIR = t.TempDir()
	config.ENCRYPTION_KEY = ""
	settings.Init(filepath.Join(config.DATA_DIR, "app_settings.json"))

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "Bearer upstream-key" && !strings.Contains(r.URL.RawQuery, "key=") {
			t.Errorf("auth=%q path=%s", auth, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/embeddings":
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1,0.2]}]}`))
		case r.URL.Path == "/images/generations":
			_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"QUJD"}]}`))
		case r.URL.Path == "/audio/transcriptions":
			_ = r.ParseMultipartForm(4 << 20)
			if r.FormValue("model") != "whisper-1" {
				t.Errorf("model=%q", r.FormValue("model"))
			}
			_, _ = w.Write([]byte(`{"text":"hello"}`))
		case r.URL.Path == "/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("AUDIOBYTES"))
		case r.URL.Path == "/videos":
			_, _ = w.Write([]byte(`{"task_id":"t1","status":"queued"}`))
		case r.URL.Path == "/videos/t1":
			_, _ = w.Write([]byte(`{"task_id":"t1","status":"completed","video_url":"https://example.com/v.mp4"}`))
		case strings.HasSuffix(r.URL.Path, ":predict"):
			_, _ = w.Write([]byte(`{"predictions":[{"bytesBase64Encoded":"QUJD"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	t.Cleanup(upstream.Close)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}, &models.ModelRow{}, &models.ApiKey{}); err != nil {
		t.Fatal(err)
	}
	provider := models.Provider{Name: "MediaTest", Protocol: "openai", BaseURL: upstream.URL, AuthType: "api_key", IsActive: true}
	_ = db.Create(&provider).Error
	enc, _ := crypto.EncryptValue("upstream-key")
	key := models.ApiKey{ProviderID: provider.ID, KeyValue: enc, Alias: "media", Status: "active", Weight: 1}
	_ = db.Create(&key).Error
	for _, item := range []struct{ id, typ string }{
		{"text-embedding-3-small", "embedding"}, {"imagen-3", "image"},
		{"whisper-1", "audio"}, {"tts-1", "tts"}, {"veo-2", "video"},
	} {
		_ = db.Create(&models.ModelRow{ProviderID: provider.ID, ModelID: item.id, ModelType: item.typ, IsActive: true}).Error
	}
	r := gin.New()
	RegisterProxy(r, db)
	return r, db, provider.ID
}

func TestMediaEndpoints(t *testing.T) {
	r, _, providerID := setupMediaRouter(t)

	w := doJSONRequest(r, http.MethodPost, "/v1/embeddings",
		`{"model":"text-embedding-3-small","input":"hello"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "0.1") {
		t.Fatalf("embeddings status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/v1/images/generations",
		`{"model":"imagen-3","prompt":"cat"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "QUJD") {
		t.Fatalf("images status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/v1/audio/speech",
		`{"model":"tts-1","input":"hi","voice":"alloy"}`)
	if w.Code != http.StatusOK || w.Body.String() != "AUDIOBYTES" {
		t.Fatalf("speech status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodPost, "/v1/videos",
		`{"model":"veo-2","prompt":"cat running"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"object":"video.generation"`) {
		t.Fatalf("videos status=%d body=%s", w.Code, w.Body.String())
	}
	w = doJSONRequest(r, http.MethodGet, "/v1/videos/t1?_provider_id="+strconv.Itoa(providerID), "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "https://example.com/v.mp4") {
		t.Fatalf("video status status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTranscriptionMultipart(t *testing.T) {
	r, _, _ := setupMediaRouter(t)
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	_ = writer.WriteField("model", "whisper-1")
	part, _ := writer.CreateFormFile("file", "a.mp3")
	_, _ = part.Write([]byte("fake-audio"))
	_ = writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"text":"hello"`) {
		t.Fatalf("transcription status=%d body=%s", w.Code, w.Body.String())
	}
}
