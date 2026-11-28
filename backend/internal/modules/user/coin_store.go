package user

import (
	"context"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/pkg/tx"
)

type coinBalanceRow struct {
	Balance int `db:"coin_balance"`
	Version int `db:"version"`
}

func (s *Store) coinBalance(ctx context.Context, userID int64) (int, error) {
	var balance int
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &balance, "SELECT coin_balance FROM user WHERE id = ?", userID)
	return balance, err
}

func (s *Store) lockAccount(ctx context.Context, userID int64) error {
	var id int64
	return sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &id, "SELECT id FROM user WHERE id = ? FOR UPDATE", userID)
}

func (s *Store) versionedBalance(ctx context.Context, userID int64, lock bool) (coinBalanceRow, error) {
	query := "SELECT coin_balance, version FROM user WHERE id = ?"
	if lock {
		query += " FOR UPDATE"
	}
	var row coinBalanceRow
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, query, userID)
	return row, err
}

func (s *Store) updateCoinBalance(ctx context.Context, userID int64, balance, version int) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx,
		"UPDATE user SET coin_balance = ?, version = version + 1 WHERE id = ? AND version = ?", balance, userID, version)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}
