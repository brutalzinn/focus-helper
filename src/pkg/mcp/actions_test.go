package mcp

import (
	"testing"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func TestTriggerActionsAcceptsProfileActionsArray(t *testing.T) {
	app := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	s := NewMCPServer(app, nil)
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "trigger_actions",
		Params: map[string]any{"actions": []any{
			map[string]any{"type": "SPEAK_VOICE", "text": "custom hello"},
			map[string]any{"type": "SOUND", "sound_file": "boeing/minimums.mp3"},
		}},
	})
	if resp.Error != nil {
		t.Fatal(resp.Error.Message)
	}
	result := resp.Result.(map[string]any)
	if result["success"] != true || result["actions_triggered"] != 2 {
		t.Errorf("result = %+v", result)
	}
}

func TestTriggerActionsRejectsEmptyList(t *testing.T) {
	app := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	s := NewMCPServer(app, nil)
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "trigger_actions",
		Params: map[string]any{"actions": []any{}},
	})
	if resp.Error == nil {
		t.Fatal("empty actions should error")
	}
}
