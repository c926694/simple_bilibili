package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/tx"
)

func (s *Service) CoinBalance(ctx context.Context, userID int64) (int, error) {
	balance, err := s.store.coinBalance(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errcode.UserNotFound
	}
	return balance, err
}

func (s *Service) LockForUpdate(ctx context.Context, userID int64) error {
	err := s.store.lockAccount(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return errcode.UserNotFound
	}
	return err
}

func (s *Service) ChangeCoins(ctx context.Context, userID int64, delta int) (int, error) {
	if tx.InTransaction(ctx) {
		// 互动流水和签到奖励沿用调用方的事务。
		return s.changeCoins(ctx, userID, delta)
	}
	var balance int
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		var err error
		// 独立调用时由用户模块负责提交余额修改。
		balance, err = s.changeCoins(ctx, userID, delta)
		return err
	})
	return balance, err
}

func (s *Service) changeCoins(ctx context.Context, userID int64, delta int) (int, error) {
	for attempt := 0; attempt < 4; attempt++ {
		// 冲突后读取当前版本，避免重复读取事务快照。
		row, err := s.store.versionedBalance(ctx, userID, attempt > 0)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, errcode.UserNotFound
			}
			return 0, err
		}
		balance := row.Balance + delta
		if balance < 0 {
			return row.Balance, errcode.InsufficientCoins
		}
		if delta == 0 {
			return balance, nil
		}
		changed, err := s.store.updateCoinBalance(ctx, userID, balance, row.Version)
		if err != nil {
			return 0, err
		}
		if changed {
			return balance, nil
		}
	}
	return 0, fmt.Errorf("用户 %d 的代币余额版本多次冲突", userID)
}
