// Package mcp serves Micro tools over stateless Streamable HTTP.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/qubeekio/micro/internal/core"
)

const (
	maxBody = 16 << 20 // Includes base64 expansion and the JSON-RPC envelope.
	latest  = "2025-11-25"
)

type server struct {
	tools   []tool
	call    func(context.Context, string, core.Data) (core.Data, error)
	visible func(context.Context, string) bool
}

// New returns a POST-only handler with the full catalog.
func New(call func(context.Context, string, core.Data) (core.Data, error)) http.Handler {
	return NewWithAccess(call, nil)
}

// NewWithAccess filters discovery per authenticated request. Direct calls still
// go through the service's authorization checks, including for cached tool lists.
func NewWithAccess(call func(context.Context, string, core.Data) (core.Data, error), visible func(context.Context, string) bool) http.Handler {
	return &server{tools: catalog(), call: call, visible: visible}
}

func supported(v string) bool {
	return v == latest || v == "2025-06-18"
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if len(r.Header.Values("Origin")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || typ != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	if versions := r.Header.Values("MCP-Protocol-Version"); len(versions) > 1 || len(versions) == 1 && !supported(versions[0]) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return
	}
	if !utf8.Valid(body) {
		reply(w, nil, nil, &rpcError{-32700, "Parse error"})
		return
	}
	var req map[string]json.RawMessage
	err = json.Unmarshal(body, &req)
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		reply(w, nil, nil, &rpcError{-32700, "Parse error"})
		return
	}
	var version, method string
	id := req["id"]
	if err != nil || json.Unmarshal(req["jsonrpc"], &version) != nil || version != "2.0" || json.Unmarshal(req["method"], &method) != nil || method == "" || !validID(id) || req["result"] != nil || req["error"] != nil {
		reply(w, nil, nil, &rpcError{-32600, "Invalid Request"})
		return
	}
	// Never execute a mutation sent without a request ID.
	if id == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var params core.Data
	if raw := req["params"]; raw != nil && (core.DecodeJSON(raw, &params) != nil || params == nil) {
		reply(w, id, nil, invalidParams)
		return
	}
	result, failure := s.dispatch(r.Context(), method, params)
	reply(w, id, result, failure)
}

func validID(id json.RawMessage) bool {
	if id == nil || id[0] == '"' {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

var (
	invalidParams = &rpcError{-32602, "Invalid params"}
	internalError = &rpcError{-32603, "Internal error"}
)

func reply(w http.ResponseWriter, id json.RawMessage, result core.Data, failure *rpcError) {
	msg := core.Data{"jsonrpc": "2.0", "id": id}
	if failure != nil {
		msg["error"] = failure
	} else {
		msg["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	if id == nil {
		w.WriteHeader(http.StatusBadRequest)
	}
	json.NewEncoder(w).Encode(msg)
}

func (s *server) dispatch(ctx context.Context, method string, p core.Data) (core.Data, *rpcError) {
	switch method {
	case "initialize":
		v, _ := p["protocolVersion"].(string)
		info, _ := p["clientInfo"].(core.Data)
		name, _ := info["name"].(string)
		version, _ := info["version"].(string)
		_, capabilities := p["capabilities"].(core.Data)
		if strings.TrimSpace(v) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" || !capabilities {
			return nil, invalidParams
		}
		if !supported(v) {
			v = latest
		}
		return core.Data{"protocolVersion": v, "serverInfo": core.Data{"name": "micro", "version": "1.0.0"}, "capabilities": core.Data{"tools": core.Data{}}}, nil
	case "ping":
		return core.Data{}, nil
	case "tools/list":
		tools := make([]tool, 0, len(s.tools))
		for _, t := range s.tools {
			if s.visible == nil || s.visible(ctx, t.Name) {
				tools = append(tools, t)
			}
		}
		return core.Data{"tools": tools}, nil
	case "tools/call":
		name, _ := p["name"].(string)
		args, ok := p["arguments"].(core.Data)
		if _, present := p["arguments"]; !present {
			args = core.Data{}
		} else if !ok {
			return nil, invalidParams
		}
		for _, t := range s.tools {
			if name == t.Name && t.Input.accepts(args) {
				out, err := s.call(ctx, name, args)
				return toolResult(name, out, err)
			}
		}
		return nil, invalidParams
	default:
		return nil, &rpcError{-32601, "Method not found"}
	}
}

func toolResult(name string, out core.Data, err error) (core.Data, *rpcError) {
	if err != nil {
		// Wrappers can include database diagnostics or private field values.
		for _, public := range []error{core.ErrForbidden, core.ErrConflict, core.ErrNotFound, core.ErrInvalid, core.ErrUnavailable} {
			if errors.Is(err, public) {
				return core.Data{"isError": true, "content": []core.Data{{"type": "text", "text": public.Error()}}}, nil
			}
		}
		return nil, internalError
	}
	if name == "media_preview" {
		data, _ := out["base64"].(string)
		typ, _ := out["mime"].(string)
		if data == "" || !strings.HasPrefix(typ, "image/") {
			return nil, internalError
		}
		return core.Data{"content": []core.Data{{"type": "image", "data": data, "mimeType": typ}}}, nil
	}
	if out == nil {
		out = core.Data{}
	}
	text, err := json.Marshal(out)
	if err != nil {
		return nil, internalError
	}
	return core.Data{"structuredContent": json.RawMessage(text), "content": []core.Data{{"type": "text", "text": string(text)}}}, nil
}
