// Package crypto 对应 Python 端 app/utils/crypto.py。
//
// 使用 fernet-go，与 Python cryptography 的 Fernet 完全互操作：
// 密钥格式（32 字节 base64url，44 字符含填充）与令牌格式（版本+时间戳
// +IV+CBC 密文+HMAC）逐字节一致。旧后端加密过的 api_keys.key_value、
// data/.encryption_key 均可直接沿用，无需迁移。
package crypto

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/fernet/fernet-go"

	"github.com/licorxj/localrouter/internal/config"
)

var (
	mu  sync.Mutex
	key *fernet.Key
)

func getKey() (*fernet.Key, error) {
	mu.Lock()
	defer mu.Unlock()
	if key != nil {
		return key, nil
	}

	if config.ENCRYPTION_KEY != "" {
		k, err := fernet.DecodeKey(config.ENCRYPTION_KEY)
		if err != nil {
			return nil, fmt.Errorf("ENCRYPTION_KEY 环境变量不是合法 Fernet 密钥: %w", err)
		}
		key = k
		return key, nil
	}

	// 与 Python 端同路径同格式：data/.encryption_key，内容为一行密钥字符串。
	keyPath := filepath.Join(config.DATA_DIR, ".encryption_key")
	if raw, err := os.ReadFile(keyPath); err == nil {
		k, err := fernet.DecodeKey(string(trimSpaceBytes(raw)))
		if err != nil {
			return nil, fmt.Errorf("密钥文件 %s 内容非法: %w", keyPath, err)
		}
		key = k
		return key, nil
	}

	// 生成与 Python Fernet.generate_key() 等价的 32 字节 base64url 密钥。
	var k fernet.Key
	if err := k.Generate(); err != nil {
		return nil, err
	}
	encoded := k.Encode()
	if err := os.WriteFile(keyPath, []byte(encoded), 0o600); err != nil {
		return nil, err
	}
	key = &k
	return key, nil
}

func trimSpaceBytes(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\n' || b[start] == '\r' || b[start] == '\t') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\n' || b[end-1] == '\r' || b[end-1] == '\t') {
		end--
	}
	return b[start:end]
}

// EncryptValue 对应 Python encrypt_value。
func EncryptValue(plaintext string) (string, error) {
	k, err := getKey()
	if err != nil {
		return "", err
	}
	token, err := fernet.EncryptAndSign([]byte(plaintext), k)
	if err != nil || token == nil {
		return "", fmt.Errorf("加密失败: %v", err)
	}
	return string(token), nil
}

// DecryptValue 对应 Python decrypt_value。
func DecryptValue(ciphertext string) (string, error) {
	k, err := getKey()
	if err != nil {
		return "", err
	}
	plaintext := fernet.VerifyAndDecrypt([]byte(ciphertext), 0, []*fernet.Key{k})
	if plaintext == nil {
		return "", fmt.Errorf("解密失败：密钥不匹配或密文损坏")
	}
	return string(plaintext), nil
}

// MaskKey 对应 Python mask_key（前端列表页展示用）。
func MaskKey(k string) string {
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "****" + k[len(k)-4:]
}
