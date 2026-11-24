// Package balancer 对应 Python 端 app/services/balancer.py。
//
// 职责：为一个 Provider 选出可用 key。round_robin 计数持久化在
// rotation_states 表（scope = "key_{provider_id}"），跨重启连续轮询；
// 429 冷却（cooldown_until）到期的 key 自动复活。
package balancer

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/crypto"
	"github.com/licorxj/localrouter/internal/models"
)

// ErrNoKey 表示该 Provider 当前没有可用 key（全部失效/冷却中/未配置）。
var ErrNoKey = errors.New("该平台没有可用的 API Key")

// Picked 是一次选 key 的结果。
type Picked struct {
	APIKey   models.ApiKey // 数据库行（KeyValue 为密文）
	PlainKey string        // 解密后的明文 key
}

// PickKey 按平台的 key_strategy 选 key；解密失败的候选会被跳过。
func PickKey(db *gorm.DB, provider *models.Provider) (*Picked, error) {
	var candidates []models.ApiKey
	now := time.Now().Unix()
	if err := db.Where(
		"provider_id = ? AND status = 'active' AND cooldown_until <= ?",
		provider.ID, now,
	).Order("id ASC").Find(&candidates).Error; err != nil {
		return nil, err
	}

	var usable []models.ApiKey
	for _, k := range candidates {
		if _, err := crypto.DecryptValue(k.KeyValue); err != nil {
			continue // 密文损坏/换了加密密钥：跳过，不打断整体选择
		}
		usable = append(usable, k)
	}
	if len(usable) == 0 {
		return nil, ErrNoKey
	}

	var picked models.ApiKey
	switch strings.ToLower(provider.KeyStrategy) {
	case "random":
		picked = usable[rand.Intn(len(usable))]
	case "failover":
		// TODO(移植): 对齐 balancer.py 的 failover 语义（按 weight/失败计数）
		picked = usable[0]
	default: // round_robin
		idx := nextRotationIndex(db, fmt.Sprintf("key_%d", provider.ID), len(usable))
		picked = usable[idx]
	}

	plain, err := crypto.DecryptValue(picked.KeyValue)
	if err != nil {
		return nil, err
	}
	return &Picked{APIKey: picked, PlainKey: plain}, nil
}

// nextRotationIndex 推进并返回轮询下标：picked = counter % len。
// 计数器 UPSERT 进 rotation_states（与 Python 端同表同语义）。
// TODO(移植): 逐行核对 balancer.py 的下标偏移约定。
func nextRotationIndex(db *gorm.DB, scope string, n int) int {
	if n <= 1 {
		_ = db.Exec(`
			INSERT INTO rotation_states (scope, rr_index, updated_at)
			VALUES (?, 1, strftime('%Y-%m-%d %H:%M:%f','now'))
			ON CONFLICT(scope) DO UPDATE SET rr_index = rr_index + 1,
				updated_at = strftime('%Y-%m-%d %H:%M:%f','now')`,
			scope).Error
		return 0
	}
	var idx int
	row := db.Raw(`
		INSERT INTO rotation_states (scope, rr_index, updated_at)
		VALUES (?, 1, strftime('%Y-%m-%d %H:%M:%f','now'))
		ON CONFLICT(scope) DO UPDATE SET rr_index = rr_index + 1,
			updated_at = strftime('%Y-%m-%d %H:%M:%f','now')
		RETURNING rr_index`, scope).Row()
	if err := row.Scan(&idx); err != nil {
		return 0
	}
	return idx % n
}
