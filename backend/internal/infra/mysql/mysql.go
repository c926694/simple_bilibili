package mysql

import (
	"context"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/config"
)

func Connect(ctx context.Context, cfg config.MySQL) (*sqlx.DB, error) {
	dsn := connectionConfig(cfg)
	ctx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	db, err := sqlx.ConnectContext(ctx, "mysql", dsn.FormatDSN())
	if err != nil {
		return nil, fmt.Errorf("连接 MySQL %s/%s: %w", cfg.Addr, cfg.Database, err)
	}
	configurePool(db, cfg)
	return db, nil
}

func configurePool(db *sqlx.DB, cfg config.MySQL) {
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(min(cfg.MaxIdleConns, cfg.MaxOpenConns))
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
}

func connectionConfig(cfg config.MySQL) *mysql.Config {
	dsn := mysql.NewConfig()
	dsn.User = cfg.User
	dsn.Passwd = cfg.Password
	dsn.Net = "tcp"
	dsn.Addr = cfg.Addr
	dsn.DBName = cfg.Database
	dsn.ParseTime = true
	dsn.Timeout = cfg.ConnectTimeout

	return dsn
}
