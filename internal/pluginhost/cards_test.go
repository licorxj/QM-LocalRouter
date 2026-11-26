package pluginhost

import "testing"

func TestCardFromPluginAccount(t *testing.T) {
	card := Card("workbuddy", "WorkBuddy", map[string]any{
		"id": "acc-1", "email": "user@example.com", "plan": "Pro",
		"baseRemaining": 80.0, "baseTotal": 100.0,
		"dailyClaimedAt": 2.0, "active": true,
	})
	if card["id"] != "plugin:workbuddy:acc-1" || card["identity"] != "user@example.com" {
		t.Fatalf("card=%v", card)
	}
	if card["via_plugin"] != true || card["supports_claim"] != true || card["status"] != "active" {
		t.Fatalf("flags=%v", card)
	}
	quota, _ := card["quota"].(map[string]any)
	metrics, _ := quota["metrics"].([]map[string]any)
	if len(metrics) != 1 || metrics[0]["key"] != "base" || metrics[0]["percent"] != 80.0 {
		t.Fatalf("metrics=%v", metrics)
	}
	if card["daily_claimed_at"] != 2 {
		t.Fatalf("claimed=%v", card["daily_claimed_at"])
	}
}

func TestCardEditionIdentityFallback(t *testing.T) {
	card := Card("claudedesktop", "Claude Desktop", map[string]any{"id": "abc", "name": "Claude User"})
	if card["identity"] != "Claude User" || card["supports_claim"] != false {
		t.Fatalf("card=%v", card)
	}
}
