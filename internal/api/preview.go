package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
)

// PreviewConfig is validated at startup. The destination is never selected by a caller.
type PreviewConfig struct{ Secret, URL string }

const previewTTL = 30 * time.Minute

func (p PreviewConfig) enabled(admin, editor string) bool {
	c := config.Config{Token: admin, EditorToken: editor, PreviewSecret: p.Secret, PreviewURL: p.URL}
	return p.Secret != "" && c.CheckPreview() == nil
}

// NewPreview returns a schema-scoped issuer and GET handler, or nil for both
// when disabled. Callers must authorize access before issuing a link.
func NewPreview(schema core.Schema, db Store, cfg PreviewConfig, admin, editor string) (func(ctx context.Context, collection string, id, revision int64) (core.Data, error), http.Handler) {
	if !cfg.enabled(admin, editor) {
		return nil, nil
	}
	s := service{schema: schema, db: db, preview: cfg}
	issue := func(ctx context.Context, collection string, id, revision int64) (core.Data, error) {
		return s.issuePreview(ctx, command{collection: collection, id: id, revision: revision, query: core.Query{Locale: core.Locale(ctx)}})
	}
	return issue, http.HandlerFunc(s.readPreview)
}

type previewGrant struct {
	Collection string `json:"collection"`
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Locale     string `json:"locale,omitempty"`
	Expires    int64  `json:"exp"`
	Digest     []byte `json:"hash"`
}

func (p PreviewConfig) signature(payload string) string {
	mac := hmac.New(sha256.New, []byte(p.Secret))
	mac.Write([]byte("micro.preview.v1\x00" + p.URL + "\x00" + payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (p PreviewConfig) verify(token string, now time.Time) (previewGrant, bool) {
	var grant previewGrant
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || len(token) > 4096 || !hmac.Equal([]byte(sig), []byte(p.signature(payload))) {
		return grant, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(raw, &grant) != nil {
		return grant, false
	}
	return grant, grant.Expires > now.Unix() && grant.Expires <= now.Add(previewTTL).Unix()
}

// Only a store with explicit, public-field-only revision reads may serve previews.
func (s service) snapshot(ctx context.Context, g previewGrant) ([]byte, error) {
	// Other handlers may share both the store and the signing configuration.
	if _, ok := s.schema[g.Collection]; !ok {
		return nil, core.ErrNotFound
	}
	db, ok := s.db.(interface {
		Preview(context.Context, string, int64, int64) (core.Record, error)
	})
	if !ok || s.preview.Secret == "" {
		return nil, core.ErrNotFound
	}
	r, err := db.Preview(core.WithLocale(ctx, g.Locale), g.Collection, g.ID, g.Revision)
	if err != nil {
		return nil, err
	}
	out := core.Data{"collection": g.Collection, "id": r.ID, "revision": r.Revision, "data": r.Data}
	if r.Locale != "" {
		out["locale"] = r.Locale
	}
	return json.Marshal(out)
}

func (s service) issuePreview(ctx context.Context, c command) (core.Data, error) {
	g := previewGrant{Collection: c.collection, ID: c.id, Revision: c.revision, Locale: c.query.Locale}
	if i := s.schema[c.collection].I18n; i != nil && g.Locale == "" {
		g.Locale = i.Default
	}
	body, err := s.snapshot(ctx, g)
	if err != nil {
		return nil, err
	}
	// Bind the projected bytes as well: relaxing a field's privacy later must
	// never expand what an outstanding link can read.
	digest := sha256.Sum256(body)
	g.Digest = digest[:]
	expires := time.Now().UTC().Truncate(time.Second).Add(previewTTL)
	g.Expires = expires.Unix()
	raw, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	token := payload + "." + s.preview.signature(payload)
	if len(token) > 4096 {
		return nil, core.ErrInvalid
	}
	return core.Data{"token": token, "url": s.preview.URL + "#preview=" + token, "expires_at": expires.Format(time.RFC3339)}, nil
}

func (s service) readPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.RawQuery != "" {
		fail(w, 400)
		return
	}
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	g, ok := s.preview.verify(token, time.Now())
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		fail(w, 401)
		return
	}
	body, err := s.snapshot(r.Context(), g)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrInvalid) {
			fail(w, 404)
		} else {
			fail(w, 500)
		}
		return
	}
	digest := sha256.Sum256(body)
	if !hmac.Equal(g.Digest, digest[:]) || time.Now().Unix() >= g.Expires {
		fail(w, 404)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}
