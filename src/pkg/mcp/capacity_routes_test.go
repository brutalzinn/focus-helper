package mcp

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"focus-helper/src/pkg/capacity"
)

func newTestCapacityServer(t *testing.T) *MCPServer {
	t.Helper()
	store := capacity.NewStore(filepath.Join(t.TempDir(), "runtime-state.json"))
	svc := capacity.NewService(nil, store, capacity.NewNotifier(""), 15*time.Minute)
	s := &MCPServer{}
	s.SetCapacityService(svc)
	return s
}

func TestGetCapacityStatusUnavailableWithoutService(t *testing.T) {
	s := &MCPServer{}
	resp := s.handleMethod(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "get_capacity_status"})
	if resp.Error == nil {
		t.Fatal("expected error when capacity service is not configured")
	}
}

func TestSetCapacityModeViaHTTPAndMCPAgree(t *testing.T) {
	// HTTP adapter
	sHTTP := newTestCapacityServer(t)
	body, _ := json.Marshal(capacity.ModeRequest{Mode: capacity.ModeReduced, Reason: "low sleep"})
	w := httptest.NewRecorder()
	sHTTP.handleV1Mode(w, httptest.NewRequest("POST", "/v1/mode", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("HTTP /v1/mode status = %d, body=%s", w.Code, w.Body.String())
	}
	var httpResult capacity.ModeState
	if err := json.Unmarshal(w.Body.Bytes(), &httpResult); err != nil {
		t.Fatalf("decode HTTP response: %v", err)
	}

	// MCP tool adapter, independent service instance with identical request.
	sMCP := newTestCapacityServer(t)
	resp := sMCP.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "capacity_control",
		Params: map[string]any{"action": "set_mode", "mode": "reduced", "reason": "low sleep"},
	})
	if resp.Error != nil {
		t.Fatalf("MCP capacity_control(set_mode) error: %v", resp.Error)
	}
	encoded, _ := json.Marshal(resp.Result)
	var mcpResult capacity.ModeState
	if err := json.Unmarshal(encoded, &mcpResult); err != nil {
		t.Fatalf("decode MCP response: %v", err)
	}

	if httpResult.Mode != mcpResult.Mode || httpResult.Reason != mcpResult.Reason {
		t.Errorf("HTTP and MCP results diverge: http=%+v mcp=%+v", httpResult, mcpResult)
	}
	if httpResult.Mode != capacity.ModeReduced {
		t.Errorf("expected mode reduced, got %v", httpResult.Mode)
	}
}

func TestAckCooldownHTTPRoute(t *testing.T) {
	s := newTestCapacityServer(t)
	body, _ := json.Marshal(capacity.CooldownAckRequest{Source: "human", Note: "stopping now"})
	w := httptest.NewRecorder()
	s.handleV1CooldownAck(w, httptest.NewRequest("POST", "/v1/cooldown/ack", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}
	var got capacity.CooldownState
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Acked || got.AckSource != "human" {
		t.Errorf("unexpected cooldown state: %+v", got)
	}
}

func TestRecordContextEventViaMCPTool(t *testing.T) {
	s := newTestCapacityServer(t)
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "capacity_control",
		Params: map[string]any{"action": "record_event", "key": "focus-helper:ping-weighting", "tier": "human"},
	})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}
	encoded, _ := json.Marshal(resp.Result)
	var eval capacity.Evaluation
	if err := json.Unmarshal(encoded, &eval); err != nil {
		t.Fatal(err)
	}
	if eval.DistinctContexts != 1 {
		t.Errorf("expected 1 distinct context, got %d", eval.DistinctContexts)
	}
}

func TestCapacityControlAckCooldownViaMCPTool(t *testing.T) {
	s := newTestCapacityServer(t)
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "capacity_control",
		Params: map[string]any{"action": "ack_cooldown", "source": "human", "note": "stopping now"},
	})
	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}
	encoded, _ := json.Marshal(resp.Result)
	var got capacity.CooldownState
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Acked || got.AckSource != "human" {
		t.Errorf("unexpected cooldown state: %+v", got)
	}
}

func TestCapacityControlRejectsUnknownAction(t *testing.T) {
	s := newTestCapacityServer(t)
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "capacity_control",
		Params: map[string]any{"action": "bogus"},
	})
	if resp.Error == nil {
		t.Fatal("expected error for unknown action")
	}
}

func TestToolsListIncludesCapacityTools(t *testing.T) {
	want := []string{"get_capacity_status", "capacity_control"}
	for _, name := range want {
		found := false
		for _, tool := range tools {
			if tool.Name == name {
				found = true
			}
		}
		if !found {
			t.Errorf("tools/list missing %q", name)
		}
	}
	for _, removed := range []string{"set_capacity_mode", "ack_cooldown", "record_context_event"} {
		for _, tool := range tools {
			if tool.Name == removed {
				t.Errorf("tools/list should no longer have standalone tool %q", removed)
			}
		}
	}
}
