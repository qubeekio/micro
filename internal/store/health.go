package store

import "context"

// Ready checks that the active connection pool can execute a read without migrations.
func (s *Store) Ready(ctx context.Context) error {
	var one int
	return s.pool.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}
