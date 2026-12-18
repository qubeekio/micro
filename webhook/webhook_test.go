package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestDelivery(t *testing.T) {
	for _, code := range []int{200, 202, 204, 307, 400, 500} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			t.Parallel()
			const secret = "test-signing-key"
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/hook" {
					t.Error("redirect followed")
					return
				}
				if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("expected JSON POST")
				}
				raw, err := io.ReadAll(r.Body)
				var event struct {
					ID, Type  string
					Timestamp int64
					Version   int
					Data      map[string]string
				}
				if err != nil || json.Unmarshal(raw, &event) != nil || event.Type != "form.submitted" || event.Version != 1 || event.Data["name"] != "Test" {
					t.Error("invalid envelope")
				}
				if event.ID == "" || event.ID != r.Header.Get("X-Webhook-Id") || event.Timestamp <= 0 || strconv.FormatInt(event.Timestamp, 10) != r.Header.Get("X-Webhook-Timestamp") {
					t.Error("event metadata mismatch")
				}
				mac := hmac.New(sha256.New, []byte(secret))
				fmt.Fprintf(mac, "%d.%s", event.Timestamp, raw)
				if r.Header.Get("X-Webhook-Signature") != fmt.Sprintf("sha256=%x", mac.Sum(nil)) {
					t.Error("wrong signature")
				}
				w.Header().Set("Location", "/other")
				w.WriteHeader(code)
				if code >= 300 {
					fmt.Fprint(w, secret)
				}
			}))
			defer srv.Close()
			s, err := New(srv.URL+"/hook", secret)
			if err != nil {
				t.Fatal(err)
			}
			s.client.Transport = srv.Client().Transport
			err = s.Send(t.Context(), "form.submitted", map[string]string{"name": "Test"})
			if (err == nil) != (code < 300) || (err != nil && strings.Contains(err.Error(), secret)) {
				t.Error("wrong delivery result or secret leaked")
			}
		})
	}
}

func TestConfiguration(t *testing.T) {
	for _, endpoint := range []string{"http://example.test", "https:///hook", "https://private@example.test", "https://example.test/%private"} {
		if _, err := New(endpoint, "private"); err == nil || strings.Contains(err.Error(), "private") {
			t.Error("invalid endpoint not rejected safely")
		}
	}
	s, err := New("https://example.test/private", "private")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Send(ctx, "test", nil); err == nil || strings.Contains(err.Error(), "private") {
		t.Error("cancellation not handled safely")
	}
}
