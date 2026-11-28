package interaction

import "testing"

func TestDailyCheckinsAcrossDates(t *testing.T) {
	var remembered dailyCheckins
	remembered.remember("2026-11-29", 1)
	remembered.remember("2026-11-30", 2)
	remembered.remember("2026-11-29", 3)
	if remembered.contains("2026-11-30", 1) || remembered.contains("2026-11-29", 3) ||
		!remembered.contains("2026-11-30", 2) {
		t.Fatal("跨自然日后保留的签到记录不符")
	}
}

func TestEnsureDailyCheckinMemoryHit(t *testing.T) {
	day, err := shanghaiNow()
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{}
	service.dailyCheckins.remember(day.Format("2006-01-02"), 1)
	signed, balance, err := service.EnsureDailyCheckin(t.Context(), 1)
	if err != nil || signed || balance != 0 {
		t.Fatalf("当天重复签到为 %t、%d，错误 %v", signed, balance, err)
	}
}
