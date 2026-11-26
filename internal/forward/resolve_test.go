package forward

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/licorxj/localrouter/internal/models"
)

func TestResolveModelSkipsStaleStrategyRule(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Provider{}, &models.ModelRow{}, &models.ApiKey{},
		&models.Strategy{}, &models.StrategyRule{}); err != nil {
		t.Fatal(err)
	}
	provider := models.Provider{Name: "QA", Protocol: "openai", AuthType: "api_key", IsActive: true}
	_ = db.Create(&provider).Error
	model := models.ModelRow{ProviderID: provider.ID, ModelID: "good-model", IsActive: true}
	_ = db.Create(&model).Error
	strategy := models.Strategy{Name: "qa-mix", IsActive: true}
	_ = db.Create(&strategy).Error
	_ = db.Create(&models.StrategyRule{StrategyID: strategy.ID, ProviderID: provider.ID, ModelID: 99999, IsActive: true, Priority: 0}).Error
	_ = db.Create(&models.StrategyRule{StrategyID: strategy.ID, ProviderID: provider.ID, ModelID: model.ID, IsActive: true, Priority: 1}).Error

	p, m, err := resolveModel(db, "qa-mix")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != provider.ID || m.ID != model.ID {
		t.Fatalf("got provider=%d model=%d", p.ID, m.ID)
	}
}
