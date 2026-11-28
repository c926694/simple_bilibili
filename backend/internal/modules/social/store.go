package social

import (
	"context"

	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/pkg/tx"
)

type Store struct {
	db    *sqlx.DB
	redis *redis.Client
}

func NewStore(db *sqlx.DB, client *redis.Client) *Store { return &Store{db: db, redis: client} }

func (s *Store) inTransaction(ctx context.Context, run func(context.Context) error) error {
	return tx.WithTx(ctx, s.db, run)
}

func (s *Store) exec(ctx context.Context, q string, args ...any) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, q, args...)
	return err
}

func seek(where, stamp, id string, args []any, after *position) (string, []any) {
	if after == nil {
		return where, args
	}
	return where + " AND (" + stamp + " < ? OR (" + stamp + " = ? AND " + id + " < ?))",
		append(args, after.CreatedAt, after.CreatedAt, after.ID)
}
