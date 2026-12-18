package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qubeekio/micro/internal/config"
	"github.com/qubeekio/micro/internal/core"
	"github.com/qubeekio/micro/internal/store"
)

// Runtime contains the resources shared by embedded and HTTP deployments.
type Runtime struct {
	schema core.Schema
	writer guarded
}

// Open initializes content storage without requiring HTTP configuration.
func Open(cfg *config.Config, ext Extension) (*Runtime, error) {
	if cfg == nil {
		return nil, core.ErrInvalid
	}
	c := *cfg
	if c.DBDriver == "" {
		c.DBDriver = "sqlite"
	}
	if c.DBDriver == "sqlite" && c.DBDSN == "" && c.DataDir != "" {
		c.DBDSN = filepath.Join(c.DataDir, "micro.db")
	}
	if err := c.CheckStorage(); err != nil {
		return nil, err
	}
	s, err := core.Load(c.SchemaDir)
	if err != nil {
		return nil, err
	}
	if c.DataDir != "" {
		if err = os.MkdirAll(c.DataDir, 0700); err != nil {
			return nil, fmt.Errorf("data directory: %w", err)
		}
	}
	db, err := store.OpenDSN(c.DBDriver, c.DBDSN, s)
	if err != nil {
		return nil, fmt.Errorf("app: open storage: %w", err)
	}
	return &Runtime{schema: s, writer: guarded{db, ext}}, nil
}

// Reader deliberately hides both writes and private read methods.
func (r *Runtime) Reader() Reader { return published{r.writer.Store} }

// Write runs the same policy and transactional checks as HTTP writes.
func (r *Runtime) Write(ctx context.Context, m Mutation) (core.Record, error) {
	return r.writer.Write(ctx, m.Actor, m.Action, m.Collection, m.ID, m.Revision, m.Target, m.Data)
}

// Close releases the shared connection pool.
func (r *Runtime) Close() error { return r.writer.Close() }
