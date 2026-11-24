// Package types 提供与 Python/SQLAlchemy 落库格式兼容的值类型。
//
// 兼容性契约（关键）：Python 端 DATETIME 列由 SQLite CURRENT_TIMESTAMP 生成，
// 是 naive UTC 文本（如 "2025-11-20 18:13:13.930249"）。LocalTime 按同样的
// 格式写入、并兼容解析两种后端产生过的全部形态，保证同一个 app.db 可以
// 被 Python/Go 两个后端无损互开（迁移期可随时回退到旧后端）。
package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// StorageLayout 是落库格式（与 SQLAlchemy SQLite DATETIME 一致）。
const StorageLayout = "2006-01-02 15:04:05"

// JSONLayout 是 API 输出格式（pydantic 的 ISO 序列化，秒级精度）。
const JSONLayout = "2006-01-02T15:04:05"

var scanLayouts = []string{
	"2006-01-02 15:04:05.999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05.999999",
	"2006-01-02T15:04:05",
	time.RFC3339,
	time.RFC3339Nano,
}

// LocalTime 是与 Python 端 DATETIME 列互操作的时间类型。
// 可空列请使用 *LocalTime。
type LocalTime struct{ time.Time }

// Now 返回当前时间（写入前由模型的 BeforeCreate 钩子填充）。
func Now() LocalTime { return LocalTime{time.Now()} }

// Value 按 SQLite/SQLAlchemy 兼容格式落库；零值写 NULL。
func (t LocalTime) Value() (driver.Value, error) {
	if t.IsZero() {
		return nil, nil
	}
	// Python 端 server_default=CURRENT_TIMESTAMP 写的是 UTC naive，保持一致。
	return t.UTC().Format(StorageLayout), nil
}

// Scan 兼容 Python 版历史数据与 Go 版数据的全部形态。
func (t *LocalTime) Scan(src any) error {
	if src == nil {
		t.Time = time.Time{}
		return nil
	}
	switch v := src.(type) {
	case time.Time:
		t.Time = v
		return nil
	case []byte:
		return t.parse(string(v))
	case string:
		return t.parse(v)
	default:
		return fmt.Errorf("types.LocalTime: 无法扫描 %T", src)
	}
}

func (t *LocalTime) parse(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		t.Time = time.Time{}
		return nil
	}
	for _, layout := range scanLayouts {
		if v, err := time.Parse(layout, s); err == nil {
			t.Time = v
			return nil
		}
	}
	return fmt.Errorf("types.LocalTime: 无法解析 %q", s)
}

// MarshalJSON 输出 pydantic 风格的 ISO 字符串（无时区偏移；微秒非零时带上，
// 与 Python datetime.isoformat 行为一致）。
func (t LocalTime) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	if t.Nanosecond()/1000 != 0 {
		return json.Marshal(t.Format("2006-01-02T15:04:05.999999"))
	}
	return json.Marshal(t.Format(JSONLayout))
}

// PyStr 复刻 Python str(datetime)：空格分隔、微秒非零时带小数。
// conversations 等端点直接用 str() 序列化时间，前端按该格式展示。
func PyStr(t LocalTime) string {
	if t.IsZero() {
		return ""
	}
	if t.Nanosecond()/1000 != 0 {
		return t.Format("2006-01-02 15:04:05.999999")
	}
	return t.Format("2006-01-02 15:04:05")
}

// UnmarshalJSON 接受任意 ISO 形态的字符串输入。
func (t *LocalTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	return t.parse(s)
}
