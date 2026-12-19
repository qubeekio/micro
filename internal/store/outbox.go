package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/qubeekio/micro/internal/core"
	"gorm.io/gorm"
)

// OutboxConfig enables durable, named subscriptions. Zero durations select
// a one-minute lease and a one-second retry delay.
type OutboxConfig struct{ Lease, RetryDelay time.Duration }

func (cfg OutboxConfig) normalized() (*OutboxConfig, error) {
	if cfg.Lease == 0 {
		cfg.Lease = time.Minute
	}
	if cfg.RetryDelay == 0 {
		cfg.RetryDelay = time.Second
	}
	if cfg.Lease < time.Millisecond || cfg.RetryDelay < time.Millisecond {
		return nil, core.ErrInvalid
	}
	return &cfg, nil
}

// Event contains no field values. ID is a database-local commit-ordered
// generation, not a document revision. All subscribers receive the same ID.
type Event struct {
	ID                                                int64
	Collection                                        string
	RecordID                                          int64
	Locale, Action                                    string
	Revision, PreviousHead, PreviousLive, CurrentLive int64
	CreatedAt                                         time.Time
}

type outboxClock struct {
	ID         int64 `gorm:"primaryKey;autoIncrement:false"`
	Generation int64
}
type outboxSubscriber struct {
	Name string `gorm:"primaryKey;size:64"`
}
type outboxDelivery struct {
	Subscriber          string `gorm:"primaryKey;size:64"`
	Generation          int64  `gorm:"primaryKey;autoIncrement:false"`
	Payload             Event  `gorm:"serializer:json;not null"`
	Attempt             int64
	LeaseUntil, RetryAt int64
}

func writerStamp(stamp string, enabled bool) string {
	if enabled {
		return stamp + ":outbox:v1"
	}
	return stamp
}

// All writers and registrations serialize only at the end of their transaction.
// A sequence allocated outside this lock could commit after a newer watermark.
func advanceClock(tx *gorm.DB, n int) (int64, error) {
	if err := tx.Exec("UPDATE outbox_clocks SET generation=generation+? WHERE id=1", n).Error; err != nil {
		return 0, err
	}
	var clock outboxClock
	if err := tx.Where("id=1").Take(&clock).Error; err != nil {
		return 0, err
	}
	return clock.Generation, nil
}

func enqueue(tx *gorm.DB, events []Event) error {
	generation, err := advanceClock(tx, len(events))
	if err != nil {
		return err
	}
	var consumers []outboxSubscriber
	if err := tx.Find(&consumers).Error; err != nil {
		return err
	}
	for i, event := range events {
		event.ID = generation - int64(len(events)-1-i)
		for _, consumer := range consumers {
			row := outboxDelivery{Subscriber: consumer.Name, Generation: event.ID, Payload: event}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func revisionOf(r *core.Record) int64 {
	if r == nil {
		return 0
	}
	return r.Revision
}
func eventFor(c Change, at time.Time) Event {
	return Event{Collection: c.Collection, RecordID: c.ID, Locale: c.Locale, Action: c.Action, Revision: c.Revision, PreviousHead: c.Revision - 1, PreviousLive: revisionOf(c.Before.Live), CurrentLive: revisionOf(c.After.Live), CreatedAt: at.UTC()}
}

// Subscription is a durable queue. Multiple processes may open the same name.
type Subscription struct {
	db     *gorm.DB
	name   string
	config OutboxConfig
}

var subscriberName = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// Subscribe registers before the next write or resumes an existing queue.
func (s *Store) Subscribe(ctx context.Context, name string) (*Subscription, error) {
	if !subscriberName.MatchString(name) || s.options.Outbox == nil {
		return nil, core.ErrInvalid
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := advanceClock(tx, 0); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&outboxSubscriber{}).Where("name=?", name).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return tx.Create(&outboxSubscriber{Name: name}).Error
		}
		return nil
	}, dialectOf(s.db).writeOptions())
	if err != nil {
		return nil, err
	}
	return &Subscription{db: s.db, name: name, config: *s.options.Outbox}, nil
}

// Checkpoint returns the last committed event generation. Capture it after
// scanning into a fresh index, then wait for CaughtUp before switching indexes.
func (sub *Subscription) Checkpoint(ctx context.Context) (int64, error) {
	var clock outboxClock
	err := sub.db.WithContext(ctx).Where("id=1").Take(&clock).Error
	return clock.Generation, err
}

// CaughtUp reports whether every delivery through the supplied checkpoint has
// been acknowledged. A lease is not an acknowledgement. Newer writes don't
// prevent a rebuild from finishing under sustained traffic.
func (sub *Subscription) CaughtUp(ctx context.Context, through int64) (bool, error) {
	if through < 0 {
		return false, core.ErrInvalid
	}
	var n int64
	err := sub.db.WithContext(ctx).Model(&outboxDelivery{}).Where("subscriber=? AND generation<=?", sub.name, through).Count(&n).Error
	return err == nil && n == 0, err
}

// Pending counts outstanding events, including leased and delayed deliveries.
func (sub *Subscription) Pending(ctx context.Context) (int64, error) {
	var n int64
	err := sub.db.WithContext(ctx).Model(&outboxDelivery{}).Where("subscriber=?", sub.name).Count(&n).Error
	return n, err
}

// Retry clears the retry delay, never an active lease.
func (sub *Subscription) Retry(ctx context.Context) error {
	return sub.db.WithContext(ctx).Exec("UPDATE outbox_deliveries SET retry_at=0 WHERE subscriber=? AND retry_at>0", sub.name).Error
}

// ProcessNext invokes fn outside any database transaction. A successful return
// acknowledges only the exact attempt that acquired the lease. A failed head
// blocks its own queue, not other subscribers. False means no claim was made.
func (sub *Subscription) ProcessNext(ctx context.Context, fn func(context.Context, Event) error) (bool, error) {
	if fn == nil {
		return false, core.ErrInvalid
	}
	db := sub.db.WithContext(ctx)
	var row outboxDelivery
	err := db.Where("subscriber=?", sub.name).Order("generation").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := time.Now()
	if row.LeaseUntil > now.UnixMilli() || row.RetryAt > now.UnixMilli() {
		return false, nil
	}
	until := now.Add(sub.config.Lease)
	claim := db.Exec(`UPDATE outbox_deliveries SET attempt=attempt+1,lease_until=?,retry_at=0
 WHERE subscriber=? AND generation=? AND attempt=? AND lease_until<=? AND retry_at<=?`, until.UnixMilli(), sub.name, row.Generation, row.Attempt, now.UnixMilli(), now.UnixMilli())
	if claim.Error != nil || claim.RowsAffected != 1 {
		return false, claim.Error
	}
	work, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	handlerErr := fn(work, row.Payload)
	if handlerErr == nil {
		handlerErr = work.Err()
	}
	var result *gorm.DB
	if handlerErr == nil {
		result = db.Exec("DELETE FROM outbox_deliveries WHERE subscriber=? AND generation=? AND attempt=? AND lease_until>?", sub.name, row.Generation, row.Attempt+1, time.Now().UnixMilli())
	} else {
		result = db.Exec("UPDATE outbox_deliveries SET lease_until=0,retry_at=? WHERE subscriber=? AND generation=? AND attempt=?", time.Now().Add(sub.config.RetryDelay).UnixMilli(), sub.name, row.Generation, row.Attempt+1)
	}
	if result.Error != nil {
		return true, errors.Join(handlerErr, result.Error)
	}
	if result.RowsAffected != 1 {
		return true, errors.Join(handlerErr, fmt.Errorf("%w: lost event lease", core.ErrConflict))
	}
	return true, handlerErr
}

// Consume processes events until cancellation or a handler/storage error. The
// caller can log the error and restart Consume; failed deliveries stay queued.
func (sub *Subscription) Consume(ctx context.Context, fn func(context.Context, Event) error) error {
	for {
		processed, err := sub.ProcessNext(ctx, fn)
		if err != nil {
			return err
		}
		if !processed {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
}
