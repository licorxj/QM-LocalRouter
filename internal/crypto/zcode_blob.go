package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"os/user"
	"runtime"
	"strings"
)

// ZCodeCredentialSecret 对应 Python zcode.credential_secret()。
func ZCodeCredentialSecret() string {
	if v := os.Getenv("ZCODE_CREDENTIAL_SECRET"); v != "" {
		return v
	}
	username := os.Getenv("USERNAME")
	if username == "" {
		if u, err := user.Current(); err == nil {
			username = u.Username
		}
	}
	home, _ := os.UserHomeDir()
	platform := runtime.GOOS
	if platform == "windows" {
		platform = "win32" // Python sys.platform
	}
	return fmt.Sprintf("zcode-credential-fallback:%s:%s:%s", platform, home, username)
}

// DecryptZCodeBlob 解密 ZCode 桌面端 enc:v1 凭据；非 enc:v1 的值原样返回。
// 格式：enc:v1:<base64url(iv)>.<base64url(tag)>.<base64url(ciphertext)>，无 AAD。
func DecryptZCodeBlob(value string) (string, error) {
	if !strings.HasPrefix(value, "enc:v1:") {
		return value, nil
	}
	parts := strings.Split(strings.TrimPrefix(value, "enc:v1:"), ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("invalid enc:v1 payload")
	}
	decode := func(s string) ([]byte, error) {
		if rem := len(s) % 4; rem != 0 {
			s += strings.Repeat("=", 4-rem)
		}
		return base64.URLEncoding.DecodeString(s)
	}
	iv, err := decode(parts[0])
	if err != nil || len(iv) != 12 {
		return "", fmt.Errorf("invalid enc:v1 iv")
	}
	tag, err := decode(parts[1])
	if err != nil || len(tag) != 16 {
		return "", fmt.Errorf("invalid enc:v1 tag")
	}
	ct, err := decode(parts[2])
	if err != nil {
		return "", fmt.Errorf("invalid enc:v1 ciphertext")
	}
	key := sha256.Sum256([]byte(ZCodeCredentialSecret()))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ct = append(ct, tag...)
	plain, err := aead.Open(nil, iv, ct, nil)
	if err != nil {
		return "", fmt.Errorf("ZCode 本地凭据解密失败（secret 不匹配或已损坏）: %v", err)
	}
	return string(plain), nil
}
