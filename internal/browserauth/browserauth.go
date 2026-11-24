// Package browserauth 对应 Python 端 app/services/browser_auth.py。
//
// JWT 构造与 Python 逐字节一致（同样的 b64url 无填充、同样的 payload 键、
// 同样的 HS256），密钥同样存放在 app_settings.json 的 jwt_secret 键中：
// 两个后端签发/校验的令牌完全互认。
package browserauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"github.com/licorxj/localrouter/internal/settings"
)

const pbkdf2Iters = 200000

// HashPassword 对应 Python hash_password：pbkdf2$<iters>$<salt>$<hexdigest>。
func HashPassword(password string) string {
	salt := randHex(16)
	digest := pbkdf2.Key([]byte(password), []byte(salt), pbkdf2Iters, 32, sha256.New)
	return fmt.Sprintf("pbkdf2$%d$%s$%s", pbkdf2Iters, salt, hex.EncodeToString(digest))
}

// VerifyPassword 对应 Python verify_password。
func VerifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	digest := pbkdf2.Key([]byte(password), []byte(parts[2]), iters, 32, sha256.New)
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest)), []byte(parts[3])) == 1
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func ensureJWTSecret() string {
	data := settings.Get()
	secret := settings.GetString(data, "jwt_secret", "")
	if secret == "" {
		secret = randHex(32)
		_ = settings.SetValue("jwt_secret", secret)
	}
	return secret
}

// SetAdminCredentials 对应 Python set_admin_credentials。
func SetAdminCredentials(username, password string) {
	u := strings.TrimSpace(username)
	if u == "" {
		u = "admin"
	}
	_ = settings.SetValue("admin_username", u)
	_ = settings.SetValue("admin_password_hash", HashPassword(password))
}

// VerifyAdminLogin 对应 Python verify_admin_login。
func VerifyAdminLogin(username, password string) bool {
	data := settings.Get()
	storedUser := settings.GetString(data, "admin_username", "admin")
	storedHash := settings.GetString(data, "admin_password_hash", "")
	if storedHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(username), []byte(storedUser)) == 1 &&
		VerifyPassword(password, storedHash)
}

// MintAccessToken 对应 Python mint_access_token，返回 (token, ttlSeconds)。
func MintAccessToken(username string, ttlHours float64) (string, int) {
	data := settings.Get()
	ttlSeconds := int(ttlHours * 3600)
	if ttlHours <= 0 {
		ttlSeconds = settings.GetInt(data, "oauth_token_hours", 24) * 3600
	}
	now := time.Now().Unix()
	header := compactJSON(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload := compactJSON(map[string]any{
		"sub": username, "typ": "access", "iat": now, "exp": now + int64(ttlSeconds),
	})
	signingInput := b64url(header) + "." + b64url(payload)
	mac := hmac.New(sha256.New, []byte(ensureJWTSecret()))
	mac.Write([]byte(signingInput))
	return signingInput + "." + b64url(mac.Sum(nil)), ttlSeconds
}

// VerifyAccessToken 对应 Python verify_access_token；失败返回 nil。
func VerifyAccessToken(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	signingInput := parts[0] + "." + parts[1]
	sig, err := b64urlDecode(parts[2])
	if err != nil {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(ensureJWTSecret()))
	mac.Write([]byte(signingInput))
	if subtle.ConstantTimeCompare(mac.Sum(nil), sig) != 1 {
		return nil
	}
	var header map[string]any
	if unmarshalB64url(parts[0], &header) != nil || header["alg"] != "HS256" {
		return nil
	}
	var payload map[string]any
	if unmarshalB64url(parts[1], &payload) != nil {
		return nil
	}
	if payload["typ"] != "access" || expAsInt64(payload["exp"]) < time.Now().Unix() {
		return nil
	}
	return payload
}

// IsLoginConfigured 对应 Python is_login_configured。
func IsLoginConfigured() bool {
	return settings.GetString(settings.Get(), "admin_password_hash", "") != ""
}

// AdminCredentials 对应 Python _get_admin_credentials，返回 (用户名, 是否已配置)。
func AdminCredentials() (string, bool) {
	data := settings.Get()
	configured := settings.GetString(data, "admin_password_hash", "") != ""
	return settings.GetString(data, "admin_username", "admin"), configured
}

func expAsInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	}
	return 0
}

func compactJSON(v any) []byte {
	b, _ := json.Marshal(v) // Go json.Marshal 默认无空格，等价 separators=(",", ":")
	return b
}

func b64url(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func b64urlDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func unmarshalB64url(s string, v any) error {
	b, err := b64urlDecode(s)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
