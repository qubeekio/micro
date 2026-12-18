package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/davidbyttow/govips/v2/vips"
	"github.com/qubeekio/micro/internal/core"
)

func mockClam(t *testing.T, expected []byte, reply string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { l.Close(); <-done })
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		cmd := make([]byte, 10)
		if _, err := io.ReadFull(c, cmd); err != nil || string(cmd) != "zINSTREAM\x00" {
			t.Error("bad command")
			return
		}
		var got bytes.Buffer
		for {
			var n uint32
			if binary.Read(c, binary.BigEndian, &n) != nil || n > 65536 {
				t.Error("bad framing")
				return
			}
			if n == 0 {
				break
			}
			if _, err := io.CopyN(&got, c, int64(n)); err != nil {
				t.Error(err)
				return
			}
		}
		if !bytes.Equal(got.Bytes(), expected) {
			t.Error("scanner received different bytes")
		}
		_, _ = io.WriteString(c, reply)
	}()
	return l.Addr().String()
}

func fixture(t *testing.T, jpg bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			if x >= 40 {
				img.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				img.Set(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	var b bytes.Buffer
	if jpg {
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
		return bytes.Join([][]byte{b.Bytes()[:2], []byte("\xff\xfe\x00\x09PRIVATE"), b.Bytes()[2:]}, nil)
	}
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func newTestService(t *testing.T, dir, addr string) *Service {
	t.Helper()
	s, err := New(dir, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestPrivatePipeline(t *testing.T) {
	for _, format := range []string{"webp", "jpeg"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			data := fixture(t, format == "jpeg")
			s := newTestService(t, dir, mockClam(t, data, "stream: OK\x00"))
			call := func(action string, args core.Data) core.Data {
				t.Helper()
				m, err := s.Call(t.Context(), action, args)
				if err != nil {
					t.Fatal(action, err)
				}
				return m
			}
			upload := call("media_upload", core.Data{"base64": base64.StdEncoding.EncodeToString(data)})
			id := upload["id"].(string)
			if upload["width"] != 80 || upload["height"] != 40 || upload["size"] != len(data) || upload["averageColor"] == nil {
				t.Fatal(upload)
			}
			for _, action := range []string{"media_publish", "media_preview"} {
				if _, err := s.Call(t.Context(), action, core.Data{"id": id}); !errors.Is(err, core.ErrNotFound) {
					t.Fatal(action, err)
				}
			}
			mux := http.NewServeMux()
			s.RegisterPublic(mux)
			get := func(key string, want int) *httptest.ResponseRecorder {
				t.Helper()
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest("GET", "/media/"+key, nil))
				if w.Code != want {
					t.Fatalf("status %d want %d", w.Code, want)
				}
				return w
			}
			get(id, 404)
			var resize any = float64(12)
			h := 12
			if format == "jpeg" {
				resize = core.Data{"width": 12, "height": 8, "fit": "center"}
				h = 8
			}
			version := call("media_render", core.Data{"id": id, "x": 44, "y": 2, "width": 32, "height": 24, "resize": resize, "format": format})
			key := version["id"].(string)
			get(key, 404)
			args := core.Data{"id": key}
			preview := call("media_preview", args)
			raw, err := base64.StdEncoding.DecodeString(preview["base64"].(string))
			if err != nil || bytes.Contains(raw, []byte("PRIVATE")) || preview["mime"] != "image/"+format {
				t.Fatal("bad preview", err)
			}
			img, err := vips.NewImageFromBuffer(raw)
			if err != nil {
				t.Fatal(err)
			}
			defer img.Close()
			pt, err := img.GetPoint(1, 1)
			if err != nil || pt[0] < 230 || pt[2] > 20 || img.Width() != 12 || img.Height() != h {
				t.Fatal("wrong crop", pt, err)
			}
			get(key, 404)
			call("media_publish", args)
			call("media_publish", args)
			other := call("media_render", core.Data{"id": id})
			get(other["id"].(string), 404)
			original, err := s.read("original-" + id)
			if err != nil || !bytes.Equal(original, data) {
				t.Fatal("original changed", err)
			}
			s.Close()
			s = newTestService(t, dir, "")
			mux = http.NewServeMux()
			s.RegisterPublic(mux)
			w := get(key, 200)
			if !bytes.Equal(w.Body.Bytes(), raw) || w.Header().Get("Content-Type") != "image/"+format {
				t.Fatal("published content differs")
			}
			get(id, 404)
			for _, bad := range []core.Data{{"x": -1, "width": 4, "height": 5}, {"width": 81, "height": 2}, {"width": 1.2, "height": 4}, {"resize": 0}, {"resize": core.Data{"width": 5, "height": 6, "fit": "other"}}, {"resize": 99999}, {"format": "png"}, {"publish": true}} {
				bad["id"] = id
				if _, err := s.Call(t.Context(), "media_render", bad); !errors.Is(err, core.ErrInvalid) {
					t.Fatal(bad, err)
				}
			}
		})
	}
}

func TestUploadWithoutScanner(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	defer slog.SetDefault(previous)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	s := newTestService(t, t.TempDir(), "")
	data := fixture(t, false)
	upload := func(b []byte) error {
		_, err := s.Call(t.Context(), "media_upload", core.Data{"base64": base64.StdEncoding.EncodeToString(b)})
		return err
	}
	if !strings.Contains(logs.String(), "ClamAV disabled") || !strings.Contains(logs.String(), "WARN") {
		t.Fatalf("missing startup warning: %s", logs.String())
	}
	if err := upload(data); err != nil {
		t.Fatal(err)
	}
	if err := upload(data[:40]); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("corrupt image: %v", err)
	}
}

func TestScannerDiagnostics(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	defer slog.SetDefault(previous)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	data := fixture(t, false)
	for _, tc := range []struct{ reply, diagnostic string }{
		{"stream: private-signature FOUND\x00", "infected upload"},
		{"stream: private-detail ERROR\x00", "scan unavailable"},
	} {
		logs.Reset()
		addr := mockClam(t, data, tc.reply)
		s := newTestService(t, t.TempDir(), addr)
		_, err := s.upload(t.Context(), data)
		if err == nil || !strings.Contains(logs.String(), tc.diagnostic) {
			t.Fatalf("expected rejection with %q diagnostic", tc.diagnostic)
		}
		for _, secret := range []string{addr, "private-", base64.StdEncoding.EncodeToString(data)} {
			if strings.Contains(logs.String()+err.Error(), secret) {
				t.Fatal("scanner diagnostic leaked private data")
			}
		}
	}
}

func TestRejectedUploads(t *testing.T) {
	for name, reply := range map[string]string{"infected": "stream: test FOUND\x00", "error": "stream: ERROR\x00", "partial": "stream: OK", "unknown": "unknown: OK\x00", "unavailable": "", "corrupt": "stream: OK\x00"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			data := fixture(t, false)
			want := core.ErrUnavailable
			if name == "infected" {
				want = core.ErrForbidden
			}
			if name == "corrupt" {
				data = data[:40]
				want = core.ErrInvalid
			}
			addr := "127.0.0.1:0"
			if name != "unavailable" {
				addr = mockClam(t, data, reply)
			}
			s := newTestService(t, dir, addr)
			if _, err := s.Call(t.Context(), "media_upload", core.Data{"base64": base64.StdEncoding.EncodeToString(data)}); !errors.Is(err, want) || strings.Contains(err.Error(), addr) || strings.Contains(err.Error(), "FOUND") {
				t.Fatalf("got %v want %v", err, want)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestInvalidInput(t *testing.T) {
	s := newTestService(t, t.TempDir(), "")
	for _, v := range []string{"", "!!!!", "R0lGODlh", strings.Repeat("A", base64.StdEncoding.EncodedLen(maxBytes)+4)} {
		if _, err := s.Call(t.Context(), "media_upload", core.Data{"base64": v}); !errors.Is(err, core.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := s.Call(t.Context(), "media_publish", core.Data{"id": "../original"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestPublicFileErrors(t *testing.T) {
	t.Parallel()
	s := newTestService(t, t.TempDir(), "")
	mux := http.NewServeMux()
	s.RegisterPublic(mux)
	id := strings.Repeat("a", 32)
	check := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/media/"+id, nil))
		if w.Code != want || strings.Contains(w.Body.String(), id) {
			t.Fatalf("got %d %q", w.Code, w.Body.String())
		}
	}
	check(http.StatusNotFound)
	s.Close()
	check(http.StatusInternalServerError)
}
