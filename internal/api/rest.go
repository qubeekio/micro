package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/translation"
)

func (s service) rest(tool string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := command{tool: tool, collection: r.PathValue("collection")}
		if status := c.parse(w, r); status != 0 {
			fail(w, status)
			return
		}
		ctx := r.Context()
		if matches := r.Header.Values("If-Translation-Match"); len(matches) > 0 {
			revision := matchRevision(matches)
			if tool != "translation_create" || len(matches) != 1 || (revision == 0 && matches[0] != "0" && matches[0] != `"0"`) {
				fail(w, http.StatusBadRequest)
				return
			}
			ctx = translation.WithExpectedRevision(ctx, revision)
		}
		out, err := s.call(ctx, c)
		if err != nil {
			switch {
			case errors.Is(err, core.ErrUnavailable):
				fail(w, http.StatusServiceUnavailable)
			case errors.Is(err, core.ErrForbidden):
				fail(w, 403)
			case errors.Is(err, core.ErrNotFound):
				fail(w, 404)
			case errors.Is(err, core.ErrConflict):
				fail(w, 409)
			case errors.Is(err, core.ErrInvalid):
				fail(w, 400)
			default:
				fail(w, 500)
			}
			return
		}
		body, err := json.Marshal(out)
		if err != nil {
			fail(w, 500)
			return
		}
		if revision, ok := out["revision"].(int64); ok {
			// Shared fields and locale availability can change without a new
			// record revision. Management clients use the JSON revision for CAS.
			if s.schema[c.collection].I18n == nil {
				w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(revision, 10)))
			} else if r.Context().Value(actorKey{}) == nil {
				w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(body)))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if tool == "content_create" || tool == "translation_create" {
			w.WriteHeader(http.StatusCreated)
		}
		w.Write(body)
	}
}

func fail(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(core.Data{"error": http.StatusText(status)})
}

func positive(v string) int64 {
	n, err := strconv.ParseUint(v, 10, 63)
	if err != nil {
		return 0
	}
	return int64(n)
}

func matchRevision(values []string) int64 {
	if len(values) != 1 {
		return 0
	}
	v := values[0]
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return positive(v)
}

func (c *command) parse(w http.ResponseWriter, r *http.Request) int {
	if id := r.PathValue("id"); id != "" {
		c.id = positive(id)
		if c.id == 0 {
			return 400
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			matches := r.Header.Values("If-Match")
			if len(matches) == 0 {
				return http.StatusPreconditionRequired
			}
			c.revision = matchRevision(matches)
			if c.revision == 0 {
				return 400
			}
		}
	}
	if matches := r.Header.Values("If-Source-Match"); len(matches) > 0 {
		c.sourceRevision = matchRevision(matches)
		if c.tool != "content_patch" || c.sourceRevision == 0 {
			return 400
		}
	}
	if strings.HasPrefix(c.tool, "content_") || strings.HasPrefix(c.tool, "translation_") {
		if status := c.parseQuery(r.URL.RawQuery); status != 0 {
			return status
		}
	}
	if r.Method == "GET" || r.Method == "HEAD" {
		return 0
	}
	limit := int64(1 << 20)
	if c.tool == "media_upload" {
		limit = 16 << 20
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return 413
		}
		return 400
	}
	optional := c.tool == "content_preview" || c.tool == "content_publish" || c.tool == "content_unpublish" || c.tool == "content_delete"
	if optional && len(raw) == 0 {
		return 0
	}
	if header := r.Header.Get("Content-Type"); header != "" {
		if typ, _, err := mime.ParseMediaType(header); err != nil || typ != "application/json" {
			return 415
		}
	}
	if !utf8.Valid(raw) {
		return 400
	}
	if c.tool == "content_restore" {
		var obj map[string]int64
		if json.Unmarshal(raw, &obj) != nil || len(obj) != 1 || obj["target"] <= 0 {
			return 400
		}
		c.target = obj["target"]
		return 0
	}
	if core.DecodeJSON(raw, &c.data) != nil || c.data == nil || (optional && len(c.data) != 0) {
		return 400
	}
	return 0
}

func (c *command) parseQuery(raw string) int {
	q := &c.query
	values, err := url.ParseQuery(raw)
	if err != nil {
		return 400
	}
	for k, v := range values {
		if len(v) != 1 || !utf8.ValidString(v[0]) {
			return 400
		}
		if k == "locale" {
			q.Locale = v[0]
			continue
		}
		if c.tool == "translation_status" {
			switch k {
			case "state":
				c.state = v[0]
				continue
			case "limit", "offset":
			default:
				return 400
			}
		} else if c.tool != "content_list" {
			return 400
		}
		switch k {
		case "q":
			q.Q = v[0]
		case "sort":
			q.Sort = v[0]
		case "limit", "offset":
			n, err := strconv.Atoi(v[0])
			if err != nil || n < 0 {
				return 400
			}
			if k == "limit" {
				q.Limit = n
			} else {
				q.Offset = n
			}
		default:
			field, ok := strings.CutPrefix(k, "filter[")
			if !ok {
				return 400
			}
			field, ok = strings.CutSuffix(field, "]")
			if !ok || field == "" || strings.ContainsAny(field, "[]") {
				return 400
			}
			if q.Filter == nil {
				q.Filter = map[string]string{}
			}
			q.Filter[field] = v[0]
		}
	}
	return 0
}
