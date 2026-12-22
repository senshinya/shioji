// Package localmcp provides an authenticated loopback Streamable HTTP MCP
// server exposing read-only Shioji session history tools for cross-harness
// context recall. Concrete harness adapters may mount this server without
// importing internal/store or touching SQLite directly.
package localmcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"shioji/internal/domain"
)

const (
	HistoryServiceName = "shioji_history"
	ToolHistoryList    = "shioji_history_list"
	ToolHistorySearch  = "shioji_history_search"
	ToolHistoryRead    = "shioji_history_read"
)

// ToolSpec describes a read-only history tool in standard JSON Schema format.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// HistoryToolSpecs returns the canonical tool definitions shared by MCP servers
// and native dynamic tool registries.
func HistoryToolSpecs() []ToolSpec {
	return []ToolSpec{
		{
			Name:        ToolHistoryList,
			Description: "List earlier turns in this Shioji session (order, agent harness, status, user/assistant previews, and tool count). Read-only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"afterOrder": map[string]any{"type": "integer", "description": "Optional turn order to list after (default 0)."},
					"limit":      map[string]any{"type": "integer", "description": "Maximum number of turns to return (1-100, default 30)."},
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolHistorySearch,
			Description: "Search earlier messages and tool outputs in this Shioji session by keyword (case-insensitive). Read-only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Keyword or substring to search for."},
					"limit": map[string]any{"type": "integer", "description": "Maximum matches to return (1-30, default 15)."},
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			Name:        ToolHistoryRead,
			Description: "Read full details of a specific earlier turn in this Shioji session by its turnOrder, bounded to 16 KiB. Read-only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"turnOrder":         map[string]any{"type": "integer", "description": "1-based turn order from shioji_history_list or shioji_history_search."},
					"includeToolOutput": map[string]any{"type": "boolean", "description": "Set true to include full tool output text instead of short summaries."},
					"maxBytes":          map[string]any{"type": "integer", "description": "Maximum response bytes (1024-16384, default 16384)."},
				},
				"required":             []string{"turnOrder"},
				"additionalProperties": false,
			},
		},
	}
}

// IsHistoryTool reports whether a tool name (raw or MCP-prefixed) refers to one
// of Shioji's built-in read-only history tools.
func IsHistoryTool(name string) bool {
	if name == ToolHistoryList || name == ToolHistorySearch || name == ToolHistoryRead {
		return true
	}
	if strings.HasPrefix(name, "mcp__"+HistoryServiceName+"__") {
		suffix := strings.TrimPrefix(name, "mcp__"+HistoryServiceName+"__")
		return suffix == ToolHistoryList || suffix == ToolHistorySearch || suffix == ToolHistoryRead
	}
	return false
}

// DispatchHistoryTool executes a single read-only history tool call and returns
// its JSON payload text.
func DispatchHistoryTool(reader domain.HistoryReader, name string, rawArgs json.RawMessage) (string, bool, error) {
	if reader == nil {
		return "", false, errors.New("history reader unavailable")
	}
	switch name {
	case ToolHistoryList:
		var q domain.SessionHistoryListQuery
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &q); err != nil {
				return "", true, errors.New("invalid arguments for shioji_history_list")
			}
		}
		turns, err := reader.ListTurns(q)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(map[string]any{"turns": turns})
		return string(b), true, err
	case ToolHistorySearch:
		var q domain.SessionHistorySearchQuery
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &q); err != nil {
				return "", true, errors.New("invalid arguments for shioji_history_search")
			}
		}
		hits, err := reader.SearchHistory(q)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(map[string]any{"hits": hits})
		return string(b), true, err
	case ToolHistoryRead:
		var q domain.SessionHistoryReadQuery
		if len(rawArgs) > 0 && string(rawArgs) != "null" {
			if err := json.Unmarshal(rawArgs, &q); err != nil {
				return "", true, errors.New("invalid arguments for shioji_history_read")
			}
		}
		detail, err := reader.ReadTurn(q)
		if err != nil {
			return "", true, err
		}
		b, err := json.Marshal(detail)
		return string(b), true, err
	default:
		return "", false, nil
	}
}

// HistoryServer serves read-only session history tools over loopback HTTP MCP.
type HistoryServer struct {
	URL      string
	Token    string
	listener net.Listener
	server   *http.Server
	name     string
	specs    []ToolSpec
	dispatch func(context.Context, string, json.RawMessage) (string, bool, error)
}

func StartHistoryServer(reader domain.HistoryReader) (*HistoryServer, error) {
	if reader == nil {
		return nil, errors.New("history reader is required")
	}
	return startServer(HistoryServiceName, HistoryToolSpecs(), func(_ context.Context, name string, args json.RawMessage) (string, bool, error) {
		return DispatchHistoryTool(reader, name, args)
	})
}
func startServer(name string, specs []ToolSpec, dispatch func(context.Context, string, json.RawMessage) (string, bool, error)) (*HistoryServer, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(raw[:])
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &HistoryServer{
		URL:      "http://" + listener.Addr().String() + "/mcp",
		Token:    token,
		listener: listener,
		name:     name, specs: specs, dispatch: dispatch,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handle)
	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.server.Serve(listener) }()
	return s, nil
}

func (s *HistoryServer) AuthHeader() string { return "Bearer " + s.Token }

func (s *HistoryServer) Close() error {
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return s.server.Shutdown(ctx)
}

func (s *HistoryServer) handle(w http.ResponseWriter, req *http.Request) {
	auth := req.Header.Get("Authorization")
	expected := "Bearer " + s.Token
	if subtle.ConstantTimeCompare([]byte(auth), []byte(expected)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if req.Method == http.MethodGet || req.Method == http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(req.Body, 256<<10))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var rpc struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &rpc); err != nil {
		writeRPCError(w, nil, -32700, "invalid json")
		return
	}
	// Notifications carry no id and expect 202 Accepted.
	if len(rpc.ID) == 0 || string(rpc.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch rpc.Method {
	case "initialize":
		writeRPCResult(w, rpc.ID, map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.name, "version": "1.0.0"},
		})
	case "ping":
		writeRPCResult(w, rpc.ID, map[string]any{})
	case "tools/list":
		writeRPCResult(w, rpc.ID, map[string]any{"tools": s.specs})
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(rpc.Params, &call); err != nil {
			writeRPCError(w, rpc.ID, -32602, "invalid params")
			return
		}
		text, found, err := s.dispatch(req.Context(), call.Name, call.Arguments)
		if !found {
			writeRPCError(w, rpc.ID, -32601, "unknown tool")
			return
		}
		if err != nil {
			writeRPCResult(w, rpc.ID, map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			})
			return
		}
		writeRPCResult(w, rpc.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		})
	default:
		writeRPCError(w, rpc.ID, -32601, "method not found")
	}
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": message},
	})
}
