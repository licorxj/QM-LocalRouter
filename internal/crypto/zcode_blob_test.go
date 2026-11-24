package crypto

import (
	"testing"
)

// 该密文由 Python cryptography AESGCM 生成（secret=unit-test-secret, plaintext=jwt-token）。
const zcodePythonFixture = "enc:v1:AAECAwQFBgcICQoL.fxX3wPbJTFJMd8jMBP5MHw.TMnr7EFo5Am6"

func TestDecryptZCodeBlobPythonInterop(t *testing.T) {
	t.Setenv("ZCODE_CREDENTIAL_SECRET", "unit-test-secret")
	got, err := DecryptZCodeBlob(zcodePythonFixture)
	if err != nil {
		t.Fatal(err)
	}
	if got != "jwt-token" {
		t.Fatalf("got=%q", got)
	}
}

func TestDecryptZCodeBlobPassthrough(t *testing.T) {
	got, err := DecryptZCodeBlob("plain-token")
	if err != nil || got != "plain-token" {
		t.Fatalf("got=%q err=%v", got, err)
	}
}
