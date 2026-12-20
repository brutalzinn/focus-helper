package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"focus-helper/src/pkg/capacity"
)

var errCapacityKeyRequired = errors.New("key required")

// This file wires the shared capacity.Service into both the HTTP /v1 routes
// and the MCP tools/JSON-RPC methods declared in server.go/protocol.go.
// Every handler here decodes into the same capacity.*Request structs and
// calls the same Service method, so the two transports can't drift.

func (s *MCPServer) capacityUnavailable() *MCPError {
	return &MCPError{Code: -32603, Message: "capacity service not configured"}
}

// --- JSON-RPC / MCP tool handlers ---

func (s *MCPServer) handleGetCapacityStatus(req MCPRequest) MCPResponse {
	if s.capacitySvc == nil {
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: s.capacityUnavailable()}
	}
	return MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: s.capacitySvc.GetStatus()}
}

// handleCapacityControl dispatches the capacity_control MCP tool's three
// write actions (set_mode, ack_cooldown, record_event) to the same
// capacity.Service methods the HTTP /v1/mode, /v1/cooldown/ack and /v1/events
// routes call, so collapsing these into one tool changes nothing underneath.
func (s *MCPServer) handleCapacityControl(req MCPRequest) MCPResponse {
	if s.capacitySvc == nil {
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: s.capacityUnavailable()}
	}
	params, _ := req.Params.(map[string]any)
	action, _ := params["action"].(string)
	switch action {
	case "set_mode":
		modeStr, _ := params["mode"].(string)
		reason, _ := params["reason"].(string)
		var ttl *time.Duration
		if secs, ok := params["ttl_seconds"].(float64); ok && secs > 0 {
			d := time.Duration(secs) * time.Second
			ttl = &d
		}
		result, err := s.capacitySvc.SetCapacityMode(capacity.Mode(modeStr), reason, ttl)
		if err != nil {
			return MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: &MCPError{Code: -32602, Message: err.Error()}}
		}
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	case "ack_cooldown":
		source, _ := params["source"].(string)
		note, _ := params["note"].(string)
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: s.capacitySvc.AckCooldown(source, note)}
	case "record_event":
		key, _ := params["key"].(string)
		if key == "" {
			return MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: &MCPError{Code: -32602, Message: "Invalid params: key required"}}
		}
		tier, _ := params["tier"].(string)
		eval := s.capacitySvc.RecordContextEvent(key, tier, time.Now())
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: eval}
	default:
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Error: &MCPError{Code: -32602, Message: "Invalid params: action must be set_mode, ack_cooldown, or record_event"}}
	}
}

// --- HTTP /v1 adapter ---

func (s *MCPServer) writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func (s *MCPServer) handleV1Status(w http.ResponseWriter, r *http.Request) {
	if s.capacitySvc == nil {
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capacity service not configured"})
		return
	}
	s.writeJSON(w, http.StatusOK, s.capacitySvc.GetStatus())
}

// postCapacityJSON is the common shape of every POST /v1/* capacity route:
// reject non-POST, require the service, decode the body into *req, then run
// call and write its result (or the error it returns) as JSON.
func postCapacityJSON[T any](s *MCPServer, w http.ResponseWriter, r *http.Request, req *T, call func(T) (any, error)) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.capacitySvc == nil {
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capacity service not configured"})
		return
	}
	if err := json.NewDecoder(r.Body).Decode(req); err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	result, err := call(*req)
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, http.StatusOK, result)
}

func (s *MCPServer) handleV1Mode(w http.ResponseWriter, r *http.Request) {
	postCapacityJSON(s, w, r, &capacity.ModeRequest{}, func(req capacity.ModeRequest) (any, error) {
		return s.capacitySvc.SetCapacityMode(req.Mode, req.Reason, req.TTL)
	})
}

func (s *MCPServer) handleV1CooldownAck(w http.ResponseWriter, r *http.Request) {
	postCapacityJSON(s, w, r, &capacity.CooldownAckRequest{}, func(req capacity.CooldownAckRequest) (any, error) {
		return s.capacitySvc.AckCooldown(req.Source, req.Note), nil
	})
}

func (s *MCPServer) handleV1Events(w http.ResponseWriter, r *http.Request) {
	postCapacityJSON(s, w, r, &capacity.ContextEventRequest{}, func(req capacity.ContextEventRequest) (any, error) {
		if req.Key == "" {
			return nil, errCapacityKeyRequired
		}
		return s.capacitySvc.RecordContextEvent(req.Key, req.Tier, time.Now()), nil
	})
}
