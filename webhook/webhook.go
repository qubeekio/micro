// Package webhook delivers signed JSON events to a fixed HTTPS endpoint.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Sender is safe for concurrent deliveries. Create it with New.
type Sender struct {
	endpoint string
	secret   []byte
	client   http.Client
}

// New accepts a trusted HTTPS endpoint and a shared signing secret.
func New(endpoint, secret string) (*Sender, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.TrimSpace(secret) == "" {
		return nil, errors.New("webhook: invalid endpoint or secret")
	}
	return &Sender{endpoint: endpoint, secret: []byte(secret), client: http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Send posts {version:1,id,type,timestamp,data} once and accepts only 2xx.
// X-Webhook-Signature is sha256=<hex HMAC-SHA256 of timestamp + "." + raw body>.
// Receivers should check X-Webhook-Timestamp (Unix seconds) for freshness,
// compare MACs in constant time and deduplicate by the signed event id.
func (s *Sender) Send(ctx context.Context, eventType string, data any) error {
	if strings.TrimSpace(eventType) == "" {
		return errors.New("webhook: missing event type")
	}
	id := rand.Text()
	now := time.Now().Unix()
	timestamp := strconv.FormatInt(now, 10)
	body, err := json.Marshal(map[string]any{"version": 1, "id": id, "type": eventType, "timestamp": now, "data": data})
	if err != nil {
		return errors.New("webhook: invalid event data")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("webhook: invalid request")
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(timestamp + "."))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Webhook-Id", id)
	req.Header.Set("X-Webhook-Timestamp", timestamp)
	req.Header.Set("X-Webhook-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := s.client.Do(req)
	// Transport errors may contain the private endpoint URL.
	if err != nil {
		return errors.New("webhook: delivery failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("webhook: delivery rejected")
	}
	return nil
}
