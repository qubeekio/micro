package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func post(ctx context.Context, h http.Handler, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, "POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func rpc(t *testing.T, h http.Handler, body string, status int) core.Data {
	t.Helper()
	w := post(t.Context(), h, body)
	var msg core.Data
	if w.Code != status || w.Header().Get("Content-Type") != "application/json" || json.Unmarshal(w.Body.Bytes(), &msg) != nil || msg["jsonrpc"] != "2.0" {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	return msg
}

func TestLifecycle(t *testing.T) {
	t.Parallel()
	h := New(nil)
	init := rpc(t, h, `{"jsonrpc":"2.0","id":"one","method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, 200)
	result := init["result"].(core.Data)
	if init["id"] != "one" || result["protocolVersion"] != "2025-06-18" || result["capabilities"].(core.Data)["tools"] == nil {
		t.Fatal(init)
	}
	for _, msg := range []string{`{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","method":"notifications/cancelled"}`, `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"media_publish","arguments":{"id":"a"}}}`} {
		w := post(t.Context(), h, msg)
		if w.Code != 202 || w.Body.Len() != 0 {
			t.Fatal(w.Code, w.Body)
		}
	}
	ping := post(t.Context(), New(nil), `{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`)
	if !strings.Contains(ping.Body.String(), `"id":9007199254740993`) || !strings.Contains(ping.Body.String(), `"result":{}`) {
		t.Fatal(ping.Body)
	}
}

func TestTools(t *testing.T) {
	t.Parallel()
	inputs := map[string]string{
		"site_describe":        `{}`,
		"collection_describe":  `{"collection":"posts"}`,
		"content_list":         `{"collection":"posts","q":"a","sort":"date","limit":5,"offset":0,"filter":{"lang":"en"}}`,
		"content_get":          `{"collection":"posts","id":1}`,
		"content_history":      `{"collection":"posts","id":1}`,
		"content_create":       `{"collection":"posts","data":{"x":1.25}}`,
		"content_patch":        `{"collection":"posts","id":1,"revision":2,"data":{"tag":null}}`,
		"content_preview":      `{"collection":"posts","id":1,"revision":2,"locale":"en"}`,
		"content_publish":      `{"collection":"posts","id":1,"revision":2}`,
		"content_unpublish":    `{"collection":"posts","id":1,"revision":2}`,
		"content_delete":       `{"collection":"posts","id":1,"revision":2}`,
		"content_restore":      `{"collection":"posts","id":1,"revision":2,"target":1}`,
		"locales_list":         `{}`,
		"translation_status":   `{"collection":"posts","locale":"en","limit":5,"offset":0}`,
		"translation_missing":  `{"collection":"posts","locale":"en"}`,
		"translation_outdated": `{"collection":"posts","locale":"en"}`,
		"translation_diff":     `{"collection":"posts","locale":"en","id":1}`,
		"translation_create":   `{"collection":"posts","locale":"en","id":1,"revision":2,"data":{"title":"Hi"}}`,
		"media_upload":         `{"base64":"YQ=="}`,
		"media_render":         `{"id":"a","x":0,"y":1,"width":10,"height":20,"resize":5,"format":"jpeg"}`,
		"media_publish":        `{"id":"a"}`,
		"media_preview":        `{"id":"a"}`,
	}
	list := rpc(t, New(nil), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200)["result"].(core.Data)["tools"].([]any)
	if len(list) != 22 || len(list) != len(inputs) {
		t.Fatal(len(list))
	}
	for _, entry := range list {
		item := entry.(core.Data)
		name := item["name"].(string)
		schema := item["inputSchema"].(core.Data)
		if name == "content_preview" {
			if item["annotations"].(core.Data)["readOnlyHint"] != true || !reflect.DeepEqual(schema["required"], []any{"collection", "id", "revision"}) {
				t.Fatal(item)
			}
		}
		input := inputs[name]
		delete(inputs, name)
		if input == "" || schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Fatal(item)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var expected core.Data
			if err := json.Unmarshal([]byte(input), &expected); err != nil {
				t.Fatal(err)
			}
			h := New(func(ctx context.Context, n string, args core.Data) (core.Data, error) {
				if n != name || ctx != t.Context() || !reflect.DeepEqual(expected, args) {
					t.Fatalf("%s: %v", n, args)
				}
				if n == "media_preview" {
					return core.Data{"base64": "YQ==", "mime": "image/jpeg"}, nil
				}
				return core.Data{"ok": true}, nil
			})
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":0,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, input)
			res := rpc(t, h, body, 200)["result"].(core.Data)
			block := res["content"].([]any)[0].(core.Data)
			if name == "media_preview" {
				if !reflect.DeepEqual(block, core.Data{"type": "image", "data": "YQ==", "mimeType": "image/jpeg"}) || res["structuredContent"] != nil {
					t.Fatal(res)
				}
			} else if block["type"] != "text" || block["text"] != `{"ok":true}` || res["structuredContent"].(core.Data)["ok"] != true {
				t.Fatal(res)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body         string
		status, code int
	}{
		{`{"jsonrpc":"2.0","id":"` + "\xff" + `","method":"ping"}`, 400, -32700}, {`{} {}`, 400, -32700}, {`[]`, 400, -32600}, {`{"method":"ping"}`, 400, -32600},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, 400, -32600},
		{`{"jsonrpc":"2.0","id":1,"method":"other"}`, 200, -32601},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":[]}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"other"}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content_preview","arguments":{"collection":"posts","revision":2}}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content_preview","arguments":{"collection":"posts","id":1}}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content_patch","arguments":{"id":2,"collection":"posts","data":{}}}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content_list","arguments":{"collection":"p","filter":{"x":2}}}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"content_get","arguments":{"collection":"p","id":2.1}}}`, 200, -32602},
		{`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"site_describe","arguments":{"extra":1}}}`, 200, -32602},
	} {
		msg := rpc(t, New(nil), tc.body, tc.status)
		if msg["error"].(core.Data)["code"] != float64(tc.code) || msg["result"] != nil {
			t.Fatal(msg)
		}
	}
	for _, cause := range []error{core.ErrConflict, core.ErrForbidden, core.ErrInvalid, core.ErrNotFound, core.ErrUnavailable, errors.New("private")} {
		h := New(func(context.Context, string, core.Data) (core.Data, error) {
			return nil, fmt.Errorf("private: %w", cause)
		})
		msg := rpc(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"site_describe"}}`, 200)
		if strings.Contains(fmt.Sprint(msg), "private") {
			t.Fatal("internal details exposed")
		}
		if cause.Error() == "private" {
			if msg["error"].(core.Data)["code"] != float64(-32603) {
				t.Fatal(msg)
			}
			continue
		}
		if msg["result"].(core.Data)["isError"] != true || !strings.Contains(fmt.Sprint(msg), cause.Error()) {
			t.Fatal(msg)
		}
	}
}

func TestHTTPGuards(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method, header, value string
		status                int
	}{
		{"GET", "Accept", "text/event-stream", 405}, {"POST", "Origin", "https://example.org", 403}, {"POST", "Origin", "", 403}, {"POST", "Content-Type", "text/plain", 415}, {"POST", "MCP-Protocol-Version", "bad", 400}, {"POST", "MCP-Protocol-Version", "2025-03-26", 400},
	} {
		r := httptest.NewRequest(tc.method, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(tc.header, tc.value)
		w := httptest.NewRecorder()
		New(nil).ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%v: got %d", tc, w.Code)
		}
	}
	if w := post(t.Context(), New(nil), strings.Repeat(" ", maxBody+1)); w.Code != 413 {
		t.Fatal(w.Code)
	}
}

func TestInitializeParams(t *testing.T) {
	t.Parallel()
	const prefix = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26",`
	const info = `"clientInfo":{"name":"test","version":"1"}`
	h := New(nil)
	for _, fields := range []string{info, info + `,"capabilities":null`, info + `,"capabilities":[]`, `"capabilities":{}`, `"capabilities":{},"clientInfo":{"name":"x"}`, `"capabilities":{},"clientInfo":{"name":123,"version":"1"}`} {
		msg := rpc(t, h, prefix+fields+`}}`, 200)
		if msg["error"].(core.Data)["code"] != float64(-32602) {
			t.Fatal(msg)
		}
	}
	msg := rpc(t, h, prefix+info+`,"capabilities":{}}}`, 200)
	if msg["result"].(core.Data)["protocolVersion"] != latest {
		t.Fatal(msg)
	}
}
