package magi

import (
	"slices"
	"testing"

	magiconfig "magi/pkg/config"
)

// The plugin config shipped with focus-helper must load with the pinned MAGI,
// resolve an endpoint for every brain, and keep focus-helper's tools wired.
func TestBundledMagiConfigLoads(t *testing.T) {
	cfg, err := magiconfig.Load("../../../magi.yaml")
	if err != nil {
		t.Fatalf("magi.yaml does not load with the pinned MAGI: %v", err)
	}
	for _, name := range []string{"melchior", "balthasar", "casper"} {
		ep, err := cfg.Endpoint(name)
		if err != nil {
			t.Fatalf("endpoint %s: %v", name, err)
		}
		if ep.BaseURL == "" || ep.Model == "" {
			t.Errorf("%s endpoint = %+v, want base_url and model", name, ep)
		}
		if slices.Contains([]string{"melchior", "balthasar", "casper"}, ep.Model) {
			t.Errorf("%s model %q is an old Ollama Modelfile persona; MAGI no longer builds it", name, ep.Model)
		}
	}
	for _, tool := range []string{"trigger_alert", "trigger_actions", "log_decision"} {
		if !slices.Contains(cfg.Tools.Expose, tool) {
			t.Errorf("tools.expose missing %s", tool)
		}
	}
	if len(cfg.Tools.MCPServers) != 1 || cfg.Tools.MCPServers[0].Command != "focushelper-mcp" {
		t.Errorf("mcp_servers = %+v, want the focushelper-mcp bridge", cfg.Tools.MCPServers)
	}
}
