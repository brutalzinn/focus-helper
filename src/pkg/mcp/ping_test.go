package mcp

import (
	"testing"

	"focus-helper/src/pkg/activity"
)

// The existing ping method doubles as an activity signal when it carries a subject.
func TestPingWithSubjectRecordsActivity(t *testing.T) {
	s := &MCPServer{}
	before := activity.LastPing()
	resp := s.handleMethod(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "ping", Params: map[string]any{"subject": "Claude: goboeing"}})
	if resp.Error != nil {
		t.Fatal(resp.Error.Message)
	}
	if !activity.LastPing().After(before) {
		t.Fatal("ping with subject did not record activity")
	}
}

// A bare ping stays a health check.
func TestBarePingIsHealthCheckOnly(t *testing.T) {
	s := &MCPServer{}
	before := activity.LastPing()
	s.handleMethod(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "ping"})
	if activity.LastPing() != before {
		t.Fatal("bare ping recorded activity")
	}
}
