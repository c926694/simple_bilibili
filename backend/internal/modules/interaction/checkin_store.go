package interaction

import (
	"context"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Store) insertCheckin(ctx context.Context, id, userID int64, date string) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx,
		"INSERT IGNORE INTO user_checkin (id,user_id,checkin_date,reward_coins) VALUES (?,?,?,1)", id, userID, date)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) checkinDays(ctx context.Context, userID int64, start, end string) ([]int, error) {
	var days []int
	err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &days, `SELECT DAY(checkin_date) FROM user_checkin
		WHERE user_id = ? AND checkin_date >= ? AND checkin_date < ?`, userID, start, end)
	return days, err
}
