package models

import (
	"reflect"

	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/types"
)

// stampCreate / stampUpdate 为各模型填充 created_at / updated_at。
// Python 端由 server_default=CURRENT_TIMESTAMP / onupdate=func.now() 实现，
// Go 端在 BeforeCreate / BeforeUpdate 钩子里显式赋值，语义一致。
func stampCreate(v any) {
	n := types.Now()
	created := reflect.ValueOf(v).Elem().FieldByName("CreatedAt")
	if created.IsValid() && created.CanSet() && created.Type() == reflect.TypeOf(n) {
		if created.Interface().(types.LocalTime).IsZero() {
			created.Set(reflect.ValueOf(n))
		}
	}
	stampUpdateWith(v, n)
}

func stampUpdate(v any) { stampUpdateWith(v, types.Now()) }

func stampUpdateWith(v any, n types.LocalTime) {
	updated := reflect.ValueOf(v).Elem().FieldByName("UpdatedAt")
	if updated.IsValid() && updated.CanSet() && updated.Type() == reflect.TypeOf(n) {
		updated.Set(reflect.ValueOf(n))
	}
}

// 保证钩子签名与 GORM 约定一致（编译期校验）。
var (
	_ func(*gorm.DB) error = (*Provider)(nil).noopHook
)

func (p *Provider) noopHook(*gorm.DB) error { return nil }
