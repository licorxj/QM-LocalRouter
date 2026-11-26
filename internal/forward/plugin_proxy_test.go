package forward

import (
	"testing"

	"github.com/licorxj/localrouter/internal/models"
)

func TestPluginAccountRef(t *testing.T) {
	key := &models.ApiKey{Alias: "plugin:fb6397923ae4", OAuthProfile: "workbuddy"}
	app, accountID, ok := pluginAccountRef(key)
	if !ok || app != "workbuddy" || accountID != "fb6397923ae4" {
		t.Fatalf("ref=(%q,%q,%v)", app, accountID, ok)
	}
	if _, _, ok := pluginAccountRef(&models.ApiKey{Alias: "other", OAuthProfile: "workbuddy"}); ok {
		t.Fatal("non-plugin alias must not match")
	}
	if _, _, ok := pluginAccountRef(&models.ApiKey{Alias: "plugin:abc"}); ok {
		t.Fatal("missing oauth_profile must not match")
	}
}
