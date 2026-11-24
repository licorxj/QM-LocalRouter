package peripherals

import "testing"

func TestStaticCatalogs(t *testing.T) {
	all := Supported("", "")
	if len(all) == 0 {
		t.Fatal("supported providers empty")
	}
	openai := Supported("openai", "")
	if len(openai) == 0 || len(openai) >= len(all) {
		t.Fatalf("protocol filter=%d all=%d", len(openai), len(all))
	}
	found := false
	for _, item := range all {
		if str(item["id"]) != "" {
			detail, ok := SupportedDetail(str(item["id"]))
			if !ok || str(detail["id"]) != str(item["id"]) {
				t.Fatalf("detail mismatch for %v", item["id"])
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no detail found")
	}
	if HotProviders() == nil {
		t.Fatal("hot providers empty")
	}
	online := OnlineProviders()
	if online["count"] == nil {
		t.Fatalf("online providers=%v", online)
	}
}

func TestVersionCompare(t *testing.T) {
	if !newer("v3.10.0", "3.9.9") || newer("3.9.9", "v3.10.0") {
		t.Fatal("version compare failed")
	}
	if got := parseVersion("V3.1.0-beta"); len(got) != 3 || got[0] != 3 || got[1] != 1 {
		t.Fatalf("parse=%v", got)
	}
}
