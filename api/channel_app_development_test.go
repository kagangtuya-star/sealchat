package api

import (
	"sealchat/utils"
	"slices"
	"testing"
)

func TestChannelAppDevelopmentPresets(t *testing.T) {
	old := utils.NormalizeMCPConfig(utils.MCPConfig{Note: "read", CallsPerMinute: 77, UploadPendingMaxMB: 99})
	if got, ok := developmentMCPConfig(old, ""); ok || got != old {
		t.Fatal("unknown preset accepted")
	}
	want := old
	want.Enabled = true
	want.ChannelApp, want.File, want.Workbench = "write", "write", "write"
	if got, ok := developmentMCPConfig(old, "development"); !ok || got != want {
		t.Fatal("development changed unrelated settings")
	}
	all, ok := developmentMCPConfig(old, "all")
	if !ok || utils.ValidateMCPConfig(all) != nil || all.CallsPerMinute != 77 || all.UploadPendingMaxMB != 99 {
		t.Fatal("invalid full preset")
	}
	for _, scope := range utils.MCPScopeCatalog {
		if !slices.Contains(all.AllowedScopes(), scope.ID) {
			t.Errorf("missing %s", scope.ID)
		}
	}
	if got, _ := developmentMCPConfig(all, "development"); got != all {
		t.Fatal("development downgraded existing settings")
	}
}
