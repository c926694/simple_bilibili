package mysql

import (
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/config"
)

func TestConfigurePool(t *testing.T) {
	db, err := sqlx.Open("mysql", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	configurePool(db, config.MySQL{
		MaxOpenConns: 12, MaxIdleConns: 8,
		ConnMaxLifetime: 15 * time.Minute, ConnMaxIdleTime: 5 * time.Minute,
	})
	if got := db.Stats().MaxOpenConnections; got != 12 {
		t.Fatalf("最大连接数为 %d，期望 12", got)
	}
}
