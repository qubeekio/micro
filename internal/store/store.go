// Package store keeps immutable content revisions and separate working and live pointers.
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Store owns the connection pool and uses a read-only schema.
type Store struct {
	db            *gorm.DB
	pool          *sql.DB
	schema        core.Schema
	options       Options
	relationStamp string
}

type contentHead struct {
	ID         int64  `gorm:"primaryKey"`
	Collection string `gorm:"index;not null"`
	// NULL keeps existing heads in the default locale without rewriting IDs.
	OriginalID *int64 `gorm:"uniqueIndex:translation"`
	Locale     string `gorm:"uniqueIndex:translation,length:16"`
	Head       int64
	Live       int64
	SharedLive int64
}

type contentRevision struct {
	SourceRevision int64
	Locale         string    `gorm:"->;-:migration"`
	LogicalID      int64     `gorm:"->;-:migration"`
	Shared         core.Data `gorm:"serializer:json;->;-:migration"`
	DefaultVisible bool      `gorm:"->;-:migration"`
	Languages      string    `gorm:"->;-:migration"`
	RecordID       int64     `gorm:"primaryKey;autoIncrement:false"`
	Revision       int64     `gorm:"primaryKey;autoIncrement:false"`
	Data           core.Data `gorm:"serializer:json;not null"`
	Actor          string
	Action         string
	Target         int64
	CreatedAt      time.Time
}

type contentKey struct {
	Collection string `gorm:"primaryKey"`
	Field      string `gorm:"primaryKey"`
	Digest     string `gorm:"primaryKey"`
	RecordID   int64  `gorm:"index"`
}

// Open opens a SQLite store.
func Open(path string, s core.Schema) (*Store, error) { return OpenDSN("sqlite", path, s) }

// OpenDSN initializes a store without logging credentials or content.
func OpenDSN(driver, dsn string, s core.Schema) (*Store, error) {
	return OpenWith(driver, dsn, s, Options{})
}

// OpenWith binds lifecycle settings before the first write.
func OpenWith(driver, dsn string, s core.Schema, opts Options) (*Store, error) {
	if opts.Outbox != nil {
		cfg, err := opts.Outbox.normalized()
		if err != nil {
			return nil, err
		}
		opts.Outbox = cfg
	}
	dialect, err := connector(driver, dsn)
	if err != nil {
		return nil, err
	}
	db, err := gorm.Open(dialect, &gorm.Config{Logger: logger.Discard, TranslateError: true, DisableAutomaticPing: true})
	if err != nil {
		return nil, errors.New("store: cannot open database")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, errors.New("store: cannot access connection pool")
	}
	if driver == "sqlite" {
		pool.SetMaxOpenConns(1)
	}
	if err := dialectOf(db).migrate(db); err != nil {
		pool.Close()
		return nil, errors.New("store: cannot initialize database")
	}
	stamp := relationStamp(s)
	if stamp != "" {
		if err := dialectOf(db).migrateRelations(db); err != nil {
			pool.Close()
			return nil, errors.New("store: cannot initialize relations")
		}
	}
	if opts.Outbox != nil {
		if err := dialectOf(db).migrateOutbox(db); err != nil {
			pool.Close()
			return nil, errors.New("store: cannot initialize outbox")
		}
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return syncKeys(tx, s, stamp, opts.Outbox != nil) }); err != nil {
		pool.Close()
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return nil, errors.Join(core.ErrConflict, errors.New("store: conflicting unique values in existing records"))
		}
		if errors.Is(err, core.ErrInvalid) {
			return nil, err
		}
		return nil, errors.New("store: cannot synchronize unique fields")
	}
	return &Store{db: db, pool: pool, schema: s, options: opts, relationStamp: stamp}, nil
}

// Close releases the database connections.
func (s *Store) Close() error { return s.pool.Close() }

func (v contentRevision) record(c core.Collection, public bool) core.Record {
	r := core.Record{Locale: v.Locale, ID: v.RecordID, Revision: v.Revision, Published: v.Action == "publish", Data: v.Data}
	if v.LogicalID != 0 {
		r.ID = v.LogicalID
	}
	if c.I18n != nil {
		if v.Locale == "" {
			r.Locale = c.I18n.Default
		} else if v.Shared != nil {
			mergeShared(c, r.Data, v.Shared)
		}
		if v.Languages != "" {
			r.AvailableLocales = available(c, v.Languages, v.DefaultVisible)
		}
	}
	if !public {
		r.SourceRevision = v.SourceRevision
		r.Actor, r.Action = v.Actor, v.Action
		return r
	}
	filterSnapshot(r.Data, c.Fields, true)
	return r
}

// Apply the current schema to every row of a decoded snapshot.
func filterSnapshot(data core.Data, fields map[string]core.Field, public bool) {
	for key, value := range data {
		f, ok := fields[key]
		if !ok || public && (f.Private || f.PublicWhen != "" && data[f.PublicWhen] != true) {
			delete(data, key)
			continue
		}
		if f.Type != "repeater" || value == nil {
			continue
		}
		rows, ok := value.([]any)
		if !ok {
			if public {
				delete(data, key)
			}
			continue
		}
		for _, item := range rows {
			row, ok := item.(core.Data)
			if !ok {
				if public {
					delete(data, key)
				}
				break
			}
			filterSnapshot(row, f.Fields, public)
		}
	}
}

func visible(db *gorm.DB, name string, public bool) *gorm.DB {
	db = db.Model(&contentRevision{}).Select("content_revisions.*, h.locale").Joins("JOIN content_heads h ON h.id=content_revisions.record_id").Where("h.collection=?", name)
	if public {
		return db.Where("revision=h.live")
	}
	return db.Where("revision=h.head AND action <> ?", "delete")
}

func readOne(db *gorm.DB) (contentRevision, error) {
	var v contentRevision
	err := db.Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = core.ErrNotFound
	}
	return v, err
}

// Get reads the working copy or the last published snapshot.
func (s *Store) get(ctx context.Context, name string, id int64, public bool) (core.Record, error) {
	c, ok := s.schema[name]
	if !ok {
		return core.Record{}, core.ErrNotFound
	}
	if id <= 0 {
		return core.Record{}, core.ErrInvalid
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil {
		return core.Record{}, err
	}
	v, err := readOne(snapshots(s.db.WithContext(ctx), name, c, locale, public).Where("h.id=?", id))
	if err != nil {
		return core.Record{}, err
	}
	return v.record(c, public), nil
}

// revisions selects one physical history without public locale fallback.
func revisions(db *gorm.DB, name string, id int64, locale string) *gorm.DB {
	db = db.Model(&contentRevision{}).Select("content_revisions.*, h.locale").
		Joins("JOIN content_heads h ON h.id=content_revisions.record_id").Where("h.collection=?", name)
	if locale == "" {
		return db.Where("h.id=? AND h.original_id IS NULL", id)
	}
	return db.Where("h.original_id=? AND h.locale=?", id, locale)
}

// Preview returns the public fields of one exact revision. A deletion invalidates
// earlier previews even if the same head is later restored or translated again.
func (s *Store) preview(ctx context.Context, name string, id, revision int64) (core.Record, error) {
	c, ok := s.schema[name]
	if !ok {
		return core.Record{}, core.ErrNotFound
	}
	if id <= 0 || revision <= 0 {
		return core.Record{}, core.ErrInvalid
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil {
		return core.Record{}, err
	}
	db := revisions(s.db.WithContext(ctx), name, id, locale).
		Where("content_revisions.revision=? AND h.head>=?", revision, revision).
		Where(`NOT EXISTS (SELECT 1 FROM content_revisions d
			WHERE d.record_id=h.id AND d.revision>=? AND d.action='delete')`, revision)
	if locale != "" {
		// Pin shared fields to the translation baseline, not a newer draft.
		db = db.Select("content_revisions.*, h.locale, src.data AS shared").
			Joins("JOIN content_heads o ON o.id=h.original_id AND o.original_id IS NULL AND o.collection=h.collection").
			Joins("JOIN content_revisions cur ON cur.record_id=o.id AND cur.revision=o.head AND cur.action <> 'delete'").
			Joins("JOIN content_revisions src ON src.record_id=o.id AND src.revision=content_revisions.source_revision AND src.revision<=o.head").
			Where(`NOT EXISTS (SELECT 1 FROM content_revisions d
				WHERE d.record_id=o.id AND d.revision>=src.revision AND d.action='delete')`)
	}
	v, err := readOne(db)
	if err != nil {
		return core.Record{}, err
	}
	v.LogicalID = id
	return v.record(c, true), nil
}

// History returns the audit trail newest first, including deletion events.
func (s *Store) History(ctx context.Context, name string, id int64) ([]core.Record, error) {
	c, ok := s.schema[name]
	if !ok {
		return nil, core.ErrNotFound
	}
	if id <= 0 {
		return nil, core.ErrInvalid
	}
	locale, err := language(c, core.Locale(ctx))
	if err != nil {
		return nil, err
	}
	db := revisions(s.db.WithContext(ctx), name, id, locale)
	var versions []contentRevision
	err = db.Order("revision DESC").Find(&versions).Error
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, core.ErrNotFound
	}
	out := make([]core.Record, len(versions))
	for i, v := range versions {
		v.LogicalID = id
		out[i] = v.record(c, false)
	}
	return out, nil
}
