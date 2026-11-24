// icons.go 对应 Python app/routers/icons.py（200 行）。
// 图片搜索（百度/必应/搜狗）+ 下载裁剪为 64x64 PNG + 本地托管。
package routers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	xdraw "golang.org/x/image/draw"

	"github.com/licorxj/localrouter/internal/config"
)

const iconSize = 64

var iconsDir = filepath.Join(config.DATA_DIR, "icons")

var ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

type searchResult struct {
	Thumb  string      `json:"thumb"`
	Width  interface{} `json:"width"`
	Height interface{} `json:"height"`
	Title  string      `json:"title"`
}

// searchBaidu / searchBing / searchSogou 与 Python 同名函数对应。
func searchBaidu(keyword string, page, count int) ([]searchResult, error) {
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	// 先访问主页拿 cookie（BAIDUID）
	req, _ := http.NewRequest(http.MethodGet, "https://image.baidu.com/", nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", "https://image.baidu.com/")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	q := url.Values{
		"tn": {"resultjson_com"}, "logid": {"1234567890"}, "ipn": {"rj"},
		"ct": {"201326592"}, "fp": {"result"}, "word": {keyword}, "queryWord": {keyword},
		"cl": {"2"}, "lm": {"-1"}, "ie": {"utf-8"}, "oe": {"utf-8"},
		"istype": {"2"}, "qc": {""}, "nc": {"1"},
		"pn": {strconv.Itoa(page * count)}, "rn": {strconv.Itoa(count)},
	}
	req, _ = http.NewRequest(http.MethodGet, "https://image.baidu.com/search/acjson?"+q.Encode(), nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", "https://image.baidu.com/")
	resp, err = client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	results := []searchResult{}
	for _, item := range data.Data {
		thumb := firstStr(item, "thumbURL", "middleURL", "hoverURL")
		if thumb != "" {
			results = append(results, searchResult{Thumb: thumb, Width: item["width"], Height: item["height"], Title: str(item, "fromPageTitleEnc")})
		}
		if len(results) >= count {
			break
		}
	}
	return results, nil
}

var murlRe = regexp.MustCompile(`murl&quot;:&quot;(https?://[^&]+)&quot;`)

func searchBing(keyword string, page, count int) ([]searchResult, error) {
	q := url.Values{"q": {keyword}, "first": {strconv.Itoa(page*count + 1)}, "count": {strconv.Itoa(count)}}
	req, _ := http.NewRequest(http.MethodGet, "https://www.bing.com/images/search?"+q.Encode(), nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	matches := murlRe.FindAllStringSubmatch(string(body), -1)
	results := []searchResult{}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		u := strings.ReplaceAll(m[1], `\u002f`, "/")
		u = strings.ReplaceAll(u, `\u003d`, "=")
		results = append(results, searchResult{Thumb: u, Width: 0, Height: 0, Title: ""})
		if len(results) >= count {
			break
		}
	}
	return results, nil
}

func searchSogou(keyword string, page, count int) ([]searchResult, error) {
	q := url.Values{
		"query": {keyword}, "mode": {"1"}, "start": {strconv.Itoa(page * count)},
		"reqType": {"ajax"}, "reqFrom": {"result"}, "tn": {"0"},
	}
	req, _ := http.NewRequest(http.MethodGet, "https://pic.sogou.com/pics?"+q.Encode(), nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", "https://pic.sogou.com/")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var data struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	results := []searchResult{}
	for _, item := range data.Items {
		if len(results) >= count {
			break
		}
		thumb := firstStr(item, "oriPicUrl", "picUrl")
		if thumb != "" {
			if !strings.HasPrefix(thumb, "http") {
				thumb = "https:" + thumb
			}
			results = append(results, searchResult{Thumb: thumb, Width: item["width"], Height: item["height"], Title: str(item, "title")})
		}
	}
	return results, nil
}

// RegisterIcons 注册 /api/icons。
func RegisterIcons(r *gin.Engine) {
	_ = os.MkdirAll(iconsDir, 0o755)

	g := r.Group("/api/icons")

	g.POST("/search", func(c *gin.Context) {
		var in struct {
			Keyword string `json:"keyword"`
			Page    int    `json:"page"`
			Count   int    `json:"count"`
			Engine  string `json:"engine"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		keyword := strings.TrimSpace(in.Keyword)
		if keyword == "" {
			apiError(c, http.StatusBadRequest, "Keyword required")
			return
		}
		count := in.Count
		if count <= 0 {
			count = 9
		}
		var results []searchResult
		var err error
		switch in.Engine {
		case "bing":
			results, err = searchBing(keyword, in.Page, count)
		case "sogou":
			results, err = searchSogou(keyword, in.Page, count)
		default:
			results, err = searchBaidu(keyword, in.Page, count)
		}
		if err != nil {
			apiError(c, http.StatusBadGateway, "Search failed: "+truncate(err.Error(), 200))
			return
		}
		c.JSON(http.StatusOK, gin.H{"results": results})
	})

	g.POST("/save", func(c *gin.Context) {
		var in struct {
			URL        string `json:"url"`
			ProviderID int    `json:"provider_id"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			apiError(c, http.StatusUnprocessableEntity, err.Error())
			return
		}
		rawURL := strings.TrimSpace(in.URL)
		if rawURL == "" {
			apiError(c, http.StatusBadRequest, "URL required")
			return
		}
		req, _ := http.NewRequest(http.MethodGet, rawURL, nil)
		req.Header.Set("User-Agent", ua)
		client := &http.Client{Timeout: 15 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			apiError(c, http.StatusBadGateway, "Download failed: "+truncate(err.Error(), 200))
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			apiError(c, http.StatusBadGateway, fmt.Sprintf("Download failed: HTTP %d", resp.StatusCode))
			return
		}
		imgBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			apiError(c, http.StatusBadGateway, "Download failed: "+truncate(err.Error(), 200))
			return
		}
		img, _, err := image.Decode(bytes.NewReader(imgBytes))
		if err != nil {
			apiError(c, http.StatusUnprocessableEntity, "Image processing failed: "+truncate(err.Error(), 200))
			return
		}
		// 居中裁剪为正方形
		bounds := img.Bounds()
		w, h := bounds.Dx(), bounds.Dy()
		size := w
		if h < size {
			size = h
		}
		left := bounds.Min.X + (w-size)/2
		top := bounds.Min.Y + (h-size)/2
		cropped := image.NewRGBA(image.Rect(0, 0, size, size))
		xdraw.Draw(cropped, cropped.Bounds(), img, image.Pt(left, top), draw.Src)
		// 缩放到 64x64（CatmullRom 近似 Pillow LANCZOS 质量）
		resized := image.NewRGBA(image.Rect(0, 0, iconSize, iconSize))
		xdraw.CatmullRom.Scale(resized, resized.Bounds(), cropped, cropped.Bounds(), draw.Src, nil)

		prefix := ""
		if in.ProviderID != 0 {
			prefix = fmt.Sprintf("provider_%d_", in.ProviderID)
		}
		filename := fmt.Sprintf("%s%s.png", prefix, randHex(8))
		filePath := filepath.Join(iconsDir, filename)
		out, err := os.Create(filePath)
		if err != nil {
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		if err := png.Encode(out, resized); err != nil {
			out.Close()
			apiError(c, http.StatusInternalServerError, err.Error())
			return
		}
		out.Close()
		c.JSON(http.StatusOK, gin.H{"path": "icons/" + filename, "filename": filename})
	})

	g.GET("/file/:filename", func(c *gin.Context) {
		name := filepath.Base(c.Param("filename"))
		path := filepath.Join(iconsDir, name)
		if _, err := os.Stat(path); err != nil {
			apiError(c, http.StatusNotFound, "Icon not found")
			return
		}
		c.File(path)
	})
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func randHex(n int) string {
	const chars = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return string(b)
}

// 确保 png 解码器注册（image/png 导入即注册，此处显式声明避免误删）。
var _ = png.Decode
