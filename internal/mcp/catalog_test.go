package mcp_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/api"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/media"
)

func request(t *testing.T, h http.Handler, token, method string, params core.Data) core.Data {
	t.Helper()
	b, err := json.Marshal(core.Data{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var msg core.Data
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &msg) != nil {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	return msg
}

func TestAuthenticatedCatalog(t *testing.T) {
	t.Parallel()
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, enabled := range []bool{false, true} {
		cfg := api.PreviewConfig{}
		if enabled {
			cfg = api.PreviewConfig{URL: "https://example.org/preview", Secret: strings.Repeat("x", 64)}
		}
		_, _, h := api.New(nil, nil, m, "admin", "editor", cfg)
		for _, token := range []string{"admin", "editor", "admin"} {
			msg := request(t, h, token, "tools/list", core.Data{})
			names := map[string]bool{}
			for _, raw := range msg["result"].(core.Data)["tools"].([]any) {
				tool := raw.(core.Data)
				name := tool["name"].(string)
				names[name] = true
				if name == "media_render" {
					props := tool["inputSchema"].(core.Data)["properties"].(core.Data)
					if !reflect.DeepEqual(props["format"].(core.Data)["enum"], []any{"jpeg", "webp"}) {
						t.Fatal(props)
					}
				}
			}
			if names["content_preview"] != enabled || !names["content_restore"] || !names["media_preview"] || !names["media_render"] {
				t.Fatal(token, enabled, names)
			}
			for _, name := range []string{"content_publish", "content_unpublish", "content_delete", "media_publish"} {
				if names[name] != (token == "admin") {
					t.Fatal(token, name, names)
				}
			}
		}
	}
}

func TestMediaThroughMCP(t *testing.T) {
	t.Parallel()
	m, err := media.New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	public, _, h := api.New(nil, nil, m, "admin", "editor")
	m.RegisterPublic(public)
	call := func(token, name string, args core.Data) core.Data {
		t.Helper()
		return request(t, h, token, "tools/call", core.Data{"name": name, "arguments": args})["result"].(core.Data)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}
	upload := call("editor", "media_upload", core.Data{"base64": base64.StdEncoding.EncodeToString(buf.Bytes())})["structuredContent"].(core.Data)
	original := upload["id"].(string)
	if call("editor", "media_upload", core.Data{})["isError"] != true {
		t.Fatal("empty media_upload accepted")
	}
	if call("editor", "media_upload", core.Data{"base64": "YQ==", "url": "https://example.com/a.png"})["isError"] != true {
		t.Fatal("both base64 and url accepted")
	}
	if call("editor", "media_upload", core.Data{"url": "https://127.0.0.1/local.png"})["isError"] != true {
		t.Fatal("loopback url accepted")
	}
	if call("editor", "media_preview", core.Data{"id": original})["isError"] != true {
		t.Fatal("original previewed")
	}
	bad := request(t, h, "editor", "tools/call", core.Data{"name": "media_render", "arguments": core.Data{"id": original, "format": "png"}})
	if bad["error"].(core.Data)["code"] != float64(-32602) {
		t.Fatal(bad)
	}
	for _, format := range []string{"jpeg", "webp"} {
		args := core.Data{"id": original, "resize": 8}
		if format == "jpeg" {
			args["format"] = format
		}
		rendered := call("editor", "media_render", args)["structuredContent"].(core.Data)
		version := core.Data{"id": rendered["id"]}
		block := call("editor", "media_preview", version)["content"].([]any)[0].(core.Data)
		data, err := base64.StdEncoding.DecodeString(block["data"].(string))
		if err != nil || block["type"] != "image" || block["mimeType"] != "image/"+format || http.DetectContentType(data) != block["mimeType"] {
			t.Fatal(err, block)
		}
		if format == "jpeg" {
			img, err := jpeg.Decode(bytes.NewReader(data))
			if err != nil || img.Bounds() != image.Rect(0, 0, 8, 8) {
				t.Fatal("invalid JPEG preview", err)
			}
		}
		if call("editor", "media_publish", version)["isError"] != true {
			t.Fatal("editor published image")
		}
		result := call("admin", "media_publish", version)["structuredContent"].(core.Data)
		w := httptest.NewRecorder()
		public.ServeHTTP(w, httptest.NewRequest("GET", result["url"].(string), nil))
		if w.Code != 200 || !bytes.Equal(data, w.Body.Bytes()) {
			t.Fatal("published bytes differ from preview")
		}
	}
}
