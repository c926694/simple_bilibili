package outbox

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

type Entry struct {
	ID        int64
	Topic     string
	Payload   []byte
	DeliverAt *time.Time `db:"deliver_at"`
}

type Store struct {
	db *sqlx.DB
}

func NewStore(db *sqlx.DB) *Store { return &Store{db: db} }

func (s *Store) Enqueue(ctx context.Context, id int64, topic string, event any) error {
	return s.enqueue(ctx, id, topic, event, nil)
}

func (s *Store) EnqueueAt(ctx context.Context, id int64, topic string, event any, at time.Time) error {
	return s.enqueue(ctx, id, topic, event, &at)
}

func (s *Store) enqueue(ctx context.Context, id int64, topic string, event any, at *time.Time) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.Executor(ctx, s.db).ExecContext(ctx, "INSERT INTO social_outbox (id,topic,payload,deliver_at) VALUES (?,?,?,?)", id, topic, payload, at)
	return err
}

func (s *Store) Pending(ctx context.Context, limit int) ([]Entry, error) {
	var rows []Entry
	err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, "SELECT id,topic,payload,deliver_at FROM social_outbox ORDER BY id LIMIT ?", limit)
	return rows, err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, "DELETE FROM social_outbox WHERE id = ?", id)
	return err
}
