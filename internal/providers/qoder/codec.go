// Package qoder 对应 Python app/services/qoder_proxy.py + qoder_quota.py。
//
// Qoder / Qoder CN 是逆向账号网关：自定义 64 字符 Base64（"$" 填充 + 三段交换）
// 编码请求体，鉴权信封用 AES-128-CBC(PKCS7) 加密身份 JSON（随机 key 同时作 IV），
// RSA-PKCS1v15 包裹 key，最后 md5 签名。这些字节必须逐字节匹配 Python，
// 否则上游拒绝。testdata/qoder/ 的黄金样本保证对照。
package qoder

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/licorxj/localrouter/internal/adapter"
)

type M = adapter.M

const version = "1.1.75"

// 自定义 Base64 字母表（64 字符）+ "$" 填充。
const alphabet = "_doRTgHZBKcGVjlvpC,@aFSx#DPuNJme&i*MzLOEn)sUrthbf%Y^w.(kIQyXqWA!"

const publicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDA8iMH5c02LilrsERw9t6Pv5Nc
4k6Pz1EaDicBMpdpxKduSZu5OANqUq8er4GM95omAGIOPOh+Nx0spthYA2BqGz+l
6HRkPJ7S236FZz73In/KVuLnwI8JJ2CbuJap8kvheCCZpmAWpb/cPx/3Vr/J6I17
XcW+ML9FoCI6AOvOzwIDAQAB
-----END PUBLIC KEY-----`

// 确定性替身：黄金样本录制时 Python 侧冻结 time=1700000000、uuid4 从 int=1
// 递增。测试时替换成相同语义即可逐字节对照（同 adapter 的做法）。
var nowUnix = func() int64 { return time.Now().Unix() }
var nowMillis = func() int64 { return time.Now().UnixMilli() }
var newUUIDHex = func() string { return strings.ReplaceAll(uuid.NewString(), "-", "") }

var publicKey *rsa.PublicKey

func rsaKey() (*rsa.PublicKey, error) {
	if publicKey != nil {
		return publicKey, nil
	}
	block, _ := pem.Decode([]byte(publicKeyPEM))
	if block == nil {
		return nil, fmt.Errorf("qoder: 解析 RSA 公钥 PEM 失败")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("qoder: 解析 RSA 公钥失败: %w", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("qoder: 公钥不是 RSA 类型")
	}
	publicKey = pub
	return pub, nil
}

// swap 对应 _swap：三段交换 s[-third:] + s[third:-third] + s[:third]。
func swap(s string) string {
	n := len(s)
	third := n / 3
	return s[n-third:] + s[third:n-third] + s[:third]
}

// Encode 对应 qoder_encode：自定义 Base64 + "$" 填充 + 三段交换。
func Encode(text string) string {
	var result []byte
	var acc uint32
	var bits int
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		for _, b := range []byte(string(r)) {
			acc = ((acc << 8) | uint32(b)) & 0xFFFFFF
			bits += 8
			for bits >= 6 {
				bits -= 6
				result = append(result, alphabet[(acc>>uint(bits))&63])
			}
		}
		i += size
	}
	if bits > 0 {
		result = append(result, alphabet[(acc<<uint(6-bits))&63])
	}
	for len(result)%4 != 0 {
		result = append(result, '$')
	}
	return swap(string(result))
}

func pkcs7Pad(data []byte) []byte {
	n := 16 - (len(data) % 16)
	out := make([]byte, len(data)+n)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = byte(n)
	}
	return out
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// pyQuote 用 Python json.dumps(..., ensure_ascii=ascii) 的字符串转义规则
// 生成带引号的 JSON 字符串。Qoder 的 blob/payload 用紧凑保序格式，
// 不能走 Go 的 map/Encoder（会按 key 排序并改变转义）。
func pyQuote(s string, ascii bool) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hexDigit[(r>>4)&0xF])
				b.WriteByte(hexDigit[r&0xF])
			} else if ascii && r > 0x7F {
				if r <= 0xFFFF {
					b.WriteString(`\u`)
					writeHex4(&b, uint16(r))
				} else {
					// 非 BMP：UTF-16 代理对
					r1, r2 := utf16.EncodeRune(r)
					b.WriteString(`\u`)
					writeHex4(&b, uint16(r1))
					b.WriteString(`\u`)
					writeHex4(&b, uint16(r2))
				}
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

const hexDigit = "0123456789abcdef"

func writeHex4(b *strings.Builder, v uint16) {
	b.WriteByte(hexDigit[(v>>12)&0xF])
	b.WriteByte(hexDigit[(v>>8)&0xF])
	b.WriteByte(hexDigit[(v>>4)&0xF])
	b.WriteByte(hexDigit[v&0xF])
}

func machineOS() string {
	arch := "x64"
	m := strings.ToLower(runtime.GOARCH)
	if m == "arm64" {
		arch = "arm64"
	}
	osName := "linux"
	switch runtime.GOOS {
	case "windows":
		osName = "win32"
	case "darwin":
		osName = "darwin"
	}
	return arch + "_" + osName
}

// CodecHeaders 对应 codec_headers：构造带签名的全部上游 header。
// credential 字段：userId / accessToken / machineId / name / email。
func CodecHeaders(cred M, path, body, cosyVersion, ideVersion string) (M, error) {
	user, _ := cred["userId"].(string)
	token, _ := cred["accessToken"].(string)
	machine, _ := cred["machineId"].(string)
	if user == "" || token == "" || machine == "" {
		return nil, fmt.Errorf("Qoder 账号凭据不完整（缺少 userId/accessToken/machineId）")
	}
	if cosyVersion == "" {
		cosyVersion = version
	}
	name, _ := cred["name"].(string)
	email, _ := cred["email"].(string)

	// 随机 AES-128 key（取 uuid hex 前 16 字节），CBC 模式下同时作 IV。
	aesKey := []byte(newUUIDHex()[:16])
	blob := `{"uid":` + pyQuote(user, true) +
		`,"aid":"","name":` + pyQuote(name, true) +
		`,"email":` + pyQuote(email, true) +
		`,"security_oauth_token":` + pyQuote(token, true) + `}`
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	padded := pkcs7Pad([]byte(blob))
	info := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, aesKey).CryptBlocks(info, padded)

	pub, err := rsaKey()
	if err != nil {
		return nil, err
	}
	wrappedBytes, err := rsa.EncryptPKCS1v15(rand.Reader, pub, aesKey)
	if err != nil {
		return nil, fmt.Errorf("qoder: RSA 包裹 key 失败: %w", err)
	}
	wrapped := b64(wrappedBytes)

	requestID := newUUIDHex()
	payloadInner := `{"version":"v1","requestId":` + pyQuote(requestID, true) +
		`,"info":` + pyQuote(b64(info), true) +
		`,"cosyVersion":` + pyQuote(cosyVersion, true) +
		`,"ideVersion":` + pyQuote(ideVersion, true) + `}`
	payload := b64([]byte(payloadInner))

	timestamp := strconv.FormatInt(nowUnix(), 10)
	cleanPath := path
	if i := strings.IndexByte(cleanPath, '?'); i >= 0 {
		cleanPath = cleanPath[:i]
	}
	if strings.HasPrefix(cleanPath, "/algo") {
		cleanPath = strings.TrimPrefix(cleanPath, "/algo")
	}
	signInput := payload + "\n" + wrapped + "\n" + timestamp + "\n" + body + "\n" + cleanPath
	sig := md5.Sum([]byte(signInput))
	authorization := "Bearer COSY." + payload + "." + fmt.Sprintf("%x", sig[:])

	return M{
		"accept":                  "application/json",
		"accept-encoding":         "identity",
		"content-type":            "application/json",
		"authorization":           authorization,
		"cosy-business-product":   "app",
		"cosy-business-type":      "agent",
		"cosy-clientip":           machine,
		"cosy-clienttype":         "10",
		"cosy-data-policy":        "disagree",
		"cosy-date":               timestamp,
		"cosy-key":                wrapped,
		"cosy-machineid":          machine,
		"cosy-machinetoken":       machine,
		"cosy-machinetype":        "5",
		"cosy-machineos":          machineOS(),
		"cosy-scene":              "app",
		"cosy-user":               user,
		"cosy-version":            cosyVersion,
		"login-version":           "v2",
	}, nil
}
