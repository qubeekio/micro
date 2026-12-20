// Package app wires isolated public, management and MCP listeners.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/qubeekio/micro/internal/api"
	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/media"
	"github.com/qubeekio/micro/internal/store"
	"github.com/qubeekio/micro/pkg/version"
)

// App owns the enabled HTTP servers and their shared resources.
type App struct {
	cfg     *config.Config
	ext     Extension
	Storage store.Options
	Modules []Module
}

// Extension runs trusted Go code compiled into a custom distribution.
type Extension struct {
	Public      func(*http.ServeMux, Reader, core.Schema) error
	BeforeWrite func(context.Context, Mutation) error
}

// Reader cannot access unpublished or private data, even when passed false.
type Reader interface {
	List(context.Context, string, core.Query, bool) (core.Page, error)
	Get(context.Context, string, int64, bool) (core.Record, error)
}
type published struct {
	db      *store.Store
	visible core.Schema
}

func (p published) List(ctx context.Context, n string, q core.Query, _ bool) (core.Page, error) {
	if _, ok := p.visible[n]; !ok {
		return core.Page{}, core.ErrNotFound
	}
	return p.db.List(ctx, n, q, true)
}
func (p published) Get(ctx context.Context, n string, id int64, _ bool) (core.Record, error) {
	if _, ok := p.visible[n]; !ok {
		return core.Record{}, core.ErrNotFound
	}
	return p.db.Get(ctx, n, id, true)
}

// Mutation is a proposed operation, before database validation and revision checks.
type Mutation struct {
	Actor, Action, Collection string
	ID, Revision, Target      int64
	Data                      core.Data
}
type guarded struct {
	*store.Store
	ext Extension
}

func (g guarded) Write(ctx context.Context, actor, action, name string, id, rev, target int64, data core.Data) (core.Record, error) {
	if g.ext.BeforeWrite != nil {
		if err := g.ext.BeforeWrite(ctx, Mutation{actor, action, name, id, rev, target, data}); err != nil {
			return core.Record{}, err
		}
	}
	return g.Store.Write(ctx, actor, action, name, id, rev, target, data)
}

// New defers all IO to Run.
func New(cfg *config.Config, ext Extension) *App { return &App{cfg: cfg, ext: ext} }

type endpoint struct {
	name, addr string
	handler    http.Handler
}

func routes(c *config.Config, s core.Schema, db *store.Store, m *media.Service, ext Extension) ([]endpoint, error) {
	return runtimeRoutes(c, &Runtime{schema: s, writer: guarded{db, ext}}, m, nil)
}

func runtimeRoutes(c *config.Config, rt *Runtime, m *media.Service, modules []Module) ([]endpoint, error) {
	db, ext := rt.writer.Store, rt.writer.ext
	s := hostSchema(rt.schema, modules)
	// Only this exact probe bypasses the private listeners' authentication.
	withReadiness := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/readyz" {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			if db.Ready(ctx) != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	content, manage, rpc := api.New(s, guarded{db, ext}, m, c.Token, c.EditorToken, api.PreviewConfig{
		Secret: c.PreviewSecret, URL: c.PreviewURL,
	})
	pub := http.NewServeMux()
	pub.Handle("/api/v1/", content)
	var endpoints []endpoint
	if c.ManageEnabled {
		endpoints = append(endpoints, endpoint{"management", c.ManageAddr, withReadiness(manage)})
	}
	if c.MCPEnabled {
		endpoints = append(endpoints, endpoint{"mcp", c.MCPAddr, withReadiness(rpc)})
	}
	if c.PublicEnabled {
		m.RegisterPublic(pub)
		pub.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(core.Data{"version": version.Version, "commit": version.Commit, "date": version.Date})
		})
		if ext.Public != nil {
			if err := ext.Public(pub, rt.Reader(), s); err != nil {
				return nil, err
			}
		}
		endpoints = append(endpoints, endpoint{"public", c.PublicAddr, withReadiness(pub)})
	}
	if err := mountModules(c, rt, modules, pub, manage, rpc); err != nil {
		return nil, err
	}
	return endpoints, nil
}

// Run starts all enabled listeners or none. Shutdown drains requests before closing storage.
func (a *App) Run() error {
	c := a.cfg
	if err := c.Check(); err != nil {
		return err
	}
	r, err := OpenWith(c, a.ext, a.Storage, a.Modules...)
	if err != nil {
		return err
	}
	defer r.Close()
	m, err := media.New(filepath.Join(c.DataDir, "media"), c.ClamAddr)
	if err != nil {
		return fmt.Errorf("media: %w", err)
	}
	defer m.Close()
	endpoints, err := runtimeRoutes(c, r, m, a.Modules)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return serve(ctx, endpoints)
}

func serve(ctx context.Context, endpoints []endpoint) error {
	if len(endpoints) == 0 {
		return errors.New("no listeners enabled")
	}
	// Bind the entire set before allowing any request to reach a handler.
	listeners := make([]net.Listener, 0, len(endpoints))
	attrs := make([]any, 0, 2*len(endpoints))
	for _, ep := range endpoints {
		l, err := net.Listen("tcp", ep.addr)
		if err != nil {
			return fmt.Errorf("%s listener: %w", ep.name, err)
		}
		defer l.Close()
		listeners = append(listeners, l)
		attrs = append(attrs, ep.name, l.Addr().String())
	}
	servers := make([]*http.Server, 0, len(endpoints))
	done := make(chan error, len(endpoints))
	for i, ep := range endpoints {
		srv := &http.Server{Handler: ep.handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768}
		servers = append(servers, srv)
		go func() { done <- srv.Serve(listeners[i]) }()
	}
	slog.Info("micro ready", attrs...)
	var err error
	select {
	case <-ctx.Done():
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	drain, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	drained := make(chan error, len(servers))
	for _, srv := range servers {
		go func() {
			e := srv.Shutdown(drain)
			if e != nil {
				_ = srv.Close()
			}
			drained <- e
		}()
	}
	for range servers {
		err = errors.Join(err, <-drained)
	}
	return err
}
