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

func (s *Store) exec(ctx context.Context, q string, args ...any) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, q, args...)
	return err
}

func (s *Store) byIDs(ctx context.Context, dst any, q string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	query, args, err := sqlx.In(q, ids)
	if err != nil {
		return err
	}
	return sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), dst, s.db.Rebind(query), args...)
}
