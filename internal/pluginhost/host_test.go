package pluginhost

import (
	"testing"

	"github.com/licorxj/localrouter/internal/config"
)

func TestToolsPayloadIncludesApplication(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	tools := toolsPayload("workbuddy")
	descriptor, ok := tools["workbuddy"].(map[string]any)
	if !ok {
		t.Fatalf("tools=%v", tools)
	}
	for _, key := range []string{"executable", "launchUri", "roamingDataDir", "metadata"} {
		if _, ok := descriptor[key]; !ok {
			t.Fatalf("descriptor missing %s: %v", key, descriptor)
		}
	}
	if _, ok := descriptor["executable"].(string); ok {
		// 本机探测到客户端时必须是非空路径。
		if descriptor["executable"].(string) == "" {
			t.Fatal("executable must not be empty when a string")
		}
	}
}

func TestSurfacedApplicationsEmptyWithoutPlugins(t *testing.T) {
	config.DATA_DIR = t.TempDir()
	if got := SurfacedApplications(); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}
