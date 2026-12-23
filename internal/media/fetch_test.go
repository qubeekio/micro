package media

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/qubeekio/micro/internal/core"
)

func TestIsPublicIP(t *testing.T) {
	t.Parallel()
	for _, blocked := range []string{
		"127.0.0.1", "127.255.255.1",
		"10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.0",
		"224.0.0.1", "240.0.0.1", "192.0.2.1",
		"::1", "::", "fe80::1", "fc00::1", "fd00::1",
		"ff02::1", "2001:db8::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "::ffff:10.0.0.5", "::ffff:100.64.0.3",
	} {
		ip := netip.MustParseAddr(blocked)
		if isPublicIP(ip) {
			t.Errorf("expected %s to be blocked", blocked)
		}
	}
	for _, allowed := range []string{"1.1.1.1", "93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		ip := netip.MustParseAddr(allowed)
		if !isPublicIP(ip) {
			t.Errorf("expected %s to be allowed", allowed)
		}
	}
}

func TestParsePublicHTTPSURL(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"",
		"http://93.184.216.34/a.png",
		"file:///etc/passwd",
		"data:image/png;base64,AAAA",
		"ftp://93.184.216.34/a.png",
		"https://user:pass@93.184.216.34/a.png",
		"https://93.184.216.34/a.png#frag",
		"https://93.184.216.34/a b.png",
		"https://93.184.216.34\\a.png",
		"https://93.184.216.34:99999/a.png",
		"https:///no-host.png",
	} {
		if _, _, _, err := parsePublicHTTPSURL(bad); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("expected ErrInvalid for %q, got %v", bad, err)
		}
	}
	u, host, port, err := parsePublicHTTPSURL("https://example.com:8443/img/cover.png?v=1")
	if err != nil || u.Scheme != "https" || host != "example.com" || port != "8443" {
		t.Fatalf("unexpected parse result: u=%v host=%q port=%q err=%v", u, host, port, err)
	}
}

func TestFetchPublicImageBlocksLoopbackAndPrivateIPs(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://127.0.0.1/secret.png",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.1/internal.png",
		"https://100.64.0.3/tailnet.png",
		"https://[::1]/local.png",
		"https://[::ffff:127.0.0.1]/mapped.png",
	} {
		if _, err := fetchPublicImage(t.Context(), raw); !errors.Is(err, core.ErrInvalid) || strings.Contains(err.Error(), "127.") || strings.Contains(err.Error(), "169.254") {
			t.Errorf("url %q: got err=%v", raw, err)
		}
	}
}

func TestMediaUploadURLPipelineAndExclusivity(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	data := fixture(t, false)
	clam := mockClam(t, data, "stream: OK\x00")
	s := newTestService(t, dir, clam)
	var gotURL string
	s.fetch = func(_ context.Context, rawURL string) ([]byte, error) {
		gotURL = rawURL
		return data, nil
	}
	out, err := s.Call(t.Context(), "media_upload", core.Data{"url": "https://cdn.example.com/photo.png"})
	if err != nil {
		t.Fatalf("url upload failed: %v", err)
	}
	if gotURL != "https://cdn.example.com/photo.png" || out["width"] != 80 || out["height"] != 40 || out["published"] != false {
		t.Fatalf("unexpected upload response: %+v url=%q", out, gotURL)
	}
	mux := http.NewServeMux()
	s.RegisterPublic(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/media/"+out["id"].(string), nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("original should stay private, got %d", w.Code)
	}
	for _, bad := range []core.Data{
		{},
		{"base64": "YQ==", "url": "https://cdn.example.com/a.png"},
		{"url": ""},
		{"url": 123},
		{"url": "https://cdn.example.com/a.png", "extra": "x"},
	} {
		if _, err := s.Call(t.Context(), "media_upload", bad); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("expected ErrInvalid for %+v, got %v", bad, err)
		}
	}
}

func TestMediaUploadURLRejectsBadPayloads(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body []byte
		err  error
	}{
		"empty":     {nil, core.ErrInvalid},
		"oversized": {bytes.Repeat([]byte{0}, maxBytes+1), core.ErrInvalid},
		"html":      {[]byte("<html>not an image</html>"), core.ErrInvalid},
		"corrupt":   {fixture(t, false)[:40], core.ErrInvalid},
		"fetchfail": {nil, core.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			s := newTestService(t, dir, "")
			s.fetch = func(context.Context, string) ([]byte, error) {
				if name == "fetchfail" {
					return nil, tc.err
				}
				return tc.body, nil
			}
			if _, err := s.Call(t.Context(), "media_upload", core.Data{"url": "https://secret-internal.example/file.png"}); !errors.Is(err, tc.err) || strings.Contains(err.Error(), "secret-internal") {
				t.Fatalf("got %v want %v", err, tc.err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected files stored: %v %v", entries, err)
			}
		})
	}
}
