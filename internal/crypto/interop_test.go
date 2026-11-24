// crypto 互操作测试：验证与 Python cryptography.Fernet 的双向兼容。
//
// 运行方式（被 scripts/interop_test.sh 驱动）：
//   go test -run TestGoToPython -v   # Go 加密，token 打到 stdout 供 Python 解密
//   FERNET_TOKEN=<py加密的token> go test -run TestPythonToGo -v
package crypto

import (
	"os"
	"testing"
)

// TestRoundtrip 自洽性：加解密回环。
func TestRoundtrip(t *testing.T) {
	token, err := EncryptValue("interop-test-你好")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	plain, err := DecryptValue(token)
	if err != nil || plain != "interop-test-你好" {
		t.Fatalf("回环失败: %q, %v", plain, err)
	}
}

// TestGoToPython 输出 token，由脚本喂给 Python 端解密验证。
func TestGoToPython(t *testing.T) {
	token, err := EncryptValue("interop-from-go")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	t.Logf("TOKEN:%s", token)
}

// TestPythonToGo 解密 Python 端加密的 token（经 FERNET_TOKEN 注入）。
func TestPythonToGo(t *testing.T) {
	token := os.Getenv("FERNET_TOKEN")
	if token == "" {
		t.Skip("未设置 FERNET_TOKEN")
	}
	plain, err := DecryptValue(token)
	if err != nil {
		t.Fatalf("解密 Python 密文失败: %v", err)
	}
	if plain != "interop-from-python" {
		t.Fatalf("明文不匹配: %q", plain)
	}
}
