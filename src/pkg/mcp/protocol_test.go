package mcp

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"focus-helper/src/pkg/activity"
)

func TestInitializeAdvertisesTools(t *testing.T) {
	resp, ok := (&MCPServer{}).handleProtocol(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "initialize"})
	if !ok || resp.Error != nil {
		t.Fatal("initialize failed")
	}
	caps := resp.Result.(map[string]any)["capabilities"].(map[string]any)
	if _, ok := caps["tools"]; !ok {
		t.Fatal("tools capability missing")
	}
}

func TestToolsListNamesEveryMethod(t *testing.T) {
	resp, _ := (&MCPServer{}).handleProtocol(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "tools/list"})
	src, _ := os.ReadFile("server.go")
	for _, tl := range resp.Result.(map[string]any)["tools"].([]tool) {
		if !strings.Contains(string(src), `case "`+tl.Name+`":`) {
			t.Errorf("tool %s has no method", tl.Name)
		}
	}
}

// Strict MCP clients (e.g. Claude Code) reject inputSchema.properties being
// JSON null; every tool with no parameters must still advertise an object.
func TestToolsAdvertiseObjectPropertiesNeverNull(t *testing.T) {
	for _, tl := range tools {
		props, ok := tl.InputSchema["properties"]
		if !ok {
			t.Errorf("tool %s has no properties key", tl.Name)
			continue
		}
		if props == nil {
			t.Errorf("tool %s has nil properties (marshals to JSON null)", tl.Name)
		}
	}
}

func TestToolsCallRunsMethod(t *testing.T) {
	before := activity.LastPing()
	resp, _ := (&MCPServer{}).handleProtocol(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call",
		Params: map[string]any{"name": "ping", "arguments": map[string]any{"subject": "Claude: test"}}})
	if resp.Result.(map[string]any)["isError"] != false {
		t.Fatalf("ping tool failed: %+v", resp.Result)
	}
	if !activity.LastPing().After(before) {
		t.Fatal("ping tool did not record activity")
	}
}

func TestToolsCallUnknownIsError(t *testing.T) {
	resp, _ := (&MCPServer{}).handleProtocol(MCPRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call",
		Params: map[string]any{"name": "nope"}})
	if resp.Result.(map[string]any)["isError"] != true {
		t.Fatal("unknown tool not reported as error")
	}
}

func TestNotificationGetsNoBody(t *testing.T) {
	w := httptest.NewRecorder()
	body := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	(&MCPServer{}).handleRequest(w, httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body)))
	if w.Code != http.StatusAccepted || strings.TrimSpace(w.Body.String()) != "" {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
}

func TestActionArraySchemaAdvertisesRChatWakeup(t *testing.T) {
	items := actionArraySchema()["items"].(map[string]any)
	props := items["properties"].(map[string]any)
	types := props["type"].(map[string]any)["enum"].([]string)
	if !slices.Contains(types, "RCHAT_WAKEUP") {
		t.Errorf("type enum = %v, want RCHAT_WAKEUP", types)
	}
	for _, name := range []string{"channel_id", "source_name", "conversation_id", "target"} {
		prop, _ := props[name].(map[string]any)
		if prop["type"] != "string" {
			t.Errorf("%s = %v, want a string property", name, props[name])
		}
	}
	metadata, _ := props["metadata"].(map[string]any)
	values, _ := metadata["additionalProperties"].(map[string]any)
	if metadata["type"] != "object" || values["type"] != "string" {
		t.Errorf("metadata = %v, want an object of strings", props["metadata"])
	}
	request, _ := props["request"].(map[string]any)
	if _, limited := request["additionalProperties"]; request["type"] != "object" || limited {
		t.Errorf("request = %v, want a free-form object", props["request"])
	}
}
