// Package api exposes separate public and authenticated content handlers.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"slices"
	"strings"

	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/mcp"
	"github.com/qubeekio/micro/internal/translation"
)

// Store returns only live, public fields when public is true.
type Store interface {
	List(ctx context.Context, name string, q core.Query, public bool) (core.Page, error)
	Get(ctx context.Context, name string, id int64, public bool) (core.Record, error)
	History(ctx context.Context, name string, id int64) ([]core.Record, error)
	Write(ctx context.Context, actor, action, name string, id, revision, target int64, data core.Data) (core.Record, error)
}

// Media accepts the media_* tool names on both transports.
type Media interface {
	Call(context.Context, string, core.Data) (core.Data, error)
}

type service struct {
	schema  core.Schema
	db      Store
	media   Media
	preview PreviewConfig
}

// New isolates public REST, authenticated management REST and authenticated MCP.
func New(schema core.Schema, db Store, media Media, token, editorToken string, preview ...PreviewConfig) (public, manage, mcpMux *http.ServeMux) {
	s := service{schema: schema, db: db, media: media}
	public = http.NewServeMux()
	if len(preview) == 1 && preview[0].enabled(token, editorToken) {
		s.preview = preview[0]
		public.HandleFunc("GET /api/v1/preview/content", s.readPreview)
	}
	public.HandleFunc("GET /api/v1/{collection}", s.rest("content_list"))
	public.HandleFunc("GET /api/v1/{collection}/{id}", s.rest("content_get"))

	private := http.NewServeMux()
	private.HandleFunc("GET /manage", s.rest("site_describe"))
	private.HandleFunc("GET /manage/{collection}/schema", s.rest("collection_describe"))
	private.HandleFunc("GET /manage/{collection}", s.rest("content_list"))
	private.HandleFunc("GET /manage/{collection}/{id}", s.rest("content_get"))
	private.HandleFunc("GET /manage/{collection}/{id}/history", s.rest("content_history"))
	private.HandleFunc("GET /manage/{collection}/translations", s.rest("translation_status"))
	private.HandleFunc("GET /manage/{collection}/{id}/diff", s.rest("translation_diff"))
	private.HandleFunc("POST /manage/{collection}/{id}/translations", s.rest("translation_create"))
	private.HandleFunc("POST /manage/{collection}", s.rest("content_create"))
	private.HandleFunc("PATCH /manage/{collection}/{id}", s.rest("content_patch"))
	private.HandleFunc("DELETE /manage/{collection}/{id}", s.rest("content_delete"))
	for _, action := range []string{"publish", "unpublish", "restore", "preview"} {
		private.HandleFunc("POST /manage/{collection}/{id}/"+action, s.rest("content_"+action))
	}
	for _, action := range []string{"upload", "render", "preview", "publish"} {
		private.HandleFunc("POST /manage/media/"+action, s.rest("media_"+action))
	}
	manage = http.NewServeMux()
	rest := Authenticate(token, editorToken, private)
	manage.Handle("/manage", rest)
	manage.Handle("/manage/", rest)

	mcpMux = http.NewServeMux()
	mcpMux.Handle("/mcp", Authenticate(token, editorToken, mcp.NewWithAccess(s.tool, s.toolVisible)))
	return public, manage, mcpMux
}

type actorKey struct{}

// IsAdmin reports whether Authenticate identified an administrator.
func IsAdmin(ctx context.Context) bool {
	return ctx.Value(actorKey{}) == "admin"
}

// Authenticate applies the management API's bearer policy to a handler.
func Authenticate(token, editorToken string, next http.Handler) http.Handler {
	admin, editor := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(editorToken))
	configured := strings.TrimSpace(token) != "" && admin != editor
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 {
			fail(w, 403)
			return
		}
		scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		key := sha256.Sum256([]byte(value))
		isAdmin := subtle.ConstantTimeCompare(key[:], admin[:])
		isEditor := subtle.ConstantTimeCompare(key[:], editor[:])
		if !configured || !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(value) == "" || len(r.Header.Values("Authorization")) != 1 || isAdmin|isEditor != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, 401)
			return
		}
		actor := "editor"
		if isAdmin == 1 {
			actor = "admin"
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

type command struct {
	tool, collection, state              string
	id, revision, target, sourceRevision int64
	query                                core.Query
	data                                 core.Data
}

func (s service) toolVisible(ctx context.Context, name string) bool {
	actor, _ := ctx.Value(actorKey{}).(string)
	if (command{tool: name}).authorize(actor) != nil {
		return false
	}
	if name == "content_preview" {
		return s.preview.Secret != ""
	}
	return !strings.HasPrefix(name, "media_") || s.media != nil
}

// The MCP catalog has already checked argument types and safe integer range.
func (s service) tool(ctx context.Context, tool string, args core.Data) (core.Data, error) {
	if strings.HasPrefix(tool, "media_") {
		return s.call(ctx, command{tool: tool, data: args})
	}
	number := func(key string) int64 { v, _ := args[key].(float64); return int64(v) }
	c := command{tool: tool, id: number("id"), revision: number("revision"), target: number("target")}
	if _, present := args["source_revision"]; present {
		c.sourceRevision = number("source_revision")
		if c.sourceRevision <= 0 {
			return nil, core.ErrInvalid
		}
	}
	c.collection, _ = args["collection"].(string)
	c.data, _ = args["data"].(core.Data)
	c.query.Locale, _ = args["locale"].(string)
	c.query.Q, _ = args["q"].(string)
	c.query.Sort, _ = args["sort"].(string)
	c.query.Limit, c.query.Offset = int(number("limit")), int(number("offset"))
	if f, ok := args["filter"].(core.Data); ok {
		c.query.Filter = make(map[string]string, len(f))
		for k, v := range f {
			c.query.Filter[k] = v.(string)
		}
	}
	return s.call(ctx, c)
}

func (c command) authorize(actor string) error {
	switch c.tool {
	case "content_list", "content_get":
	case "locales_list", "translation_status", "translation_missing", "translation_outdated", "translation_diff", "translation_create",
		"site_describe", "collection_describe", "content_history", "content_preview", "content_create", "content_patch", "content_restore", "media_upload", "media_render", "media_preview":
		if actor != "editor" && actor != "admin" {
			return core.ErrForbidden
		}
	case "content_publish", "content_unpublish", "content_delete", "media_publish":
		if actor != "admin" {
			return core.ErrForbidden
		}
	default:
		return core.ErrInvalid
	}
	return nil
}

func (s service) call(ctx context.Context, c command) (core.Data, error) {
	actor, _ := ctx.Value(actorKey{}).(string)
	if err := c.authorize(actor); err != nil {
		return nil, err
	}
	if strings.HasPrefix(c.tool, "media_") {
		if s.media == nil {
			return nil, core.ErrNotFound
		}
		return s.media.Call(ctx, c.tool, c.data)
	}
	if c.tool == "site_describe" {
		return core.Data{"collections": s.schema}, nil
	}
	if c.tool == "locales_list" {
		// Locale settings are shared across the site.
		for _, col := range s.schema {
			if i := col.I18n; i != nil {
				return core.Data{"locales": i.Locales, "default": i.Default, "fallback": i.Fallback}, nil
			}
		}
		return core.Data{"locales": []string{}}, nil
	}
	col, ok := s.schema[c.collection]
	if !ok {
		return nil, core.ErrNotFound
	}
	ctx = core.WithLocale(ctx, c.query.Locale)
	if c.sourceRevision != 0 {
		i := col.I18n
		if c.tool != "content_patch" || i == nil || c.query.Locale == "" || c.query.Locale == i.Default || !slices.Contains(i.Locales, c.query.Locale) {
			return nil, core.ErrInvalid
		}
		ctx = core.WithSourceRevision(ctx, c.sourceRevision)
	}
	if strings.HasPrefix(c.tool, "translation_") {
		return s.callTranslation(ctx, c, col, actor)
	}
	return s.callContent(ctx, c, col, actor)
}

func (s service) callTranslation(ctx context.Context, c command, col core.Collection, actor string) (core.Data, error) {
	locale := c.query.Locale
	if col.I18n == nil || locale == "" || locale == col.I18n.Default {
		return nil, core.ErrInvalid
	}
	switch c.tool {
	case "translation_status", "translation_missing", "translation_outdated":
		if c.tool != "translation_status" {
			c.state = strings.TrimPrefix(c.tool, "translation_")
		} else if c.state == "" {
			c.state = "all"
		}
		if c.query.Limit == 0 {
			c.query.Limit = 100
		}
		return translation.Status(ctx, s.db, col, locale, c.state, c.query.Offset, c.query.Limit)
	case "translation_diff":
		if c.id <= 0 {
			return nil, core.ErrInvalid
		}
		return translation.Diff(ctx, s.db, col, c.id, locale)
	case "translation_create":
		if c.id <= 0 || c.revision <= 0 || c.data == nil {
			return nil, core.ErrInvalid
		}
		return s.write(ctx, c, actor, "translate")
	default:
		return nil, core.ErrInvalid
	}
}

func (s service) callContent(ctx context.Context, c command, col core.Collection, actor string) (core.Data, error) {
	public := actor == ""
	switch c.tool {
	case "content_preview":
		return s.issuePreview(ctx, c)
	case "collection_describe":
		return core.Data{"collection": col}, nil
	case "content_list":
		page, err := s.db.List(ctx, c.collection, c.query, public)
		if err != nil {
			return nil, err
		}
		if public && col.Singleton {
			if len(page.Items) == 0 {
				return nil, core.ErrNotFound
			}
			return record(page.Items[0]), nil
		}
		return core.Data{"items": page.Items, "total": page.Total}, nil
	case "content_create":
		if c.data == nil {
			return nil, core.ErrInvalid
		}
		return s.write(ctx, c, actor, "create")
	}
	if c.id <= 0 {
		return nil, core.ErrInvalid
	}
	switch c.tool {
	case "content_history":
		rows, err := s.db.History(ctx, c.collection, c.id)
		return core.Data{"items": rows}, err
	case "content_get":
		r, err := s.db.Get(ctx, c.collection, c.id, public)
		return record(r), err
	case "content_patch", "content_restore", "content_publish", "content_unpublish", "content_delete":
		if c.revision <= 0 || (c.tool == "content_restore" && c.target <= 0) || (c.tool == "content_patch" && len(c.data) == 0) {
			return nil, core.ErrInvalid
		}
		return s.write(ctx, c, actor, strings.TrimPrefix(c.tool, "content_"))
	default:
		return nil, core.ErrInvalid
	}
}

func (s service) write(ctx context.Context, c command, actor, action string) (core.Data, error) {
	r, err := s.db.Write(ctx, actor, action, c.collection, c.id, c.revision, c.target, c.data)
	return record(r), err
}

func record(r core.Record) core.Data {
	out := core.Data{"id": r.ID, "revision": r.Revision, "published": r.Published, "data": r.Data}
	if r.Locale != "" {
		out["locale"] = r.Locale
	}
	if len(r.AvailableLocales) > 0 {
		out["available_locales"] = r.AvailableLocales
	}
	if r.SourceRevision != 0 {
		out["source_revision"] = r.SourceRevision
	}
	if r.Actor != "" {
		out["actor"] = r.Actor
	}
	if r.Action != "" {
		out["action"] = r.Action
	}
	return out
}
