package hotrank

import (
	"math"
	"testing"
	"time"
)

func TestInteractionHeat(t *testing.T) {
	monday := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tuesday := monday.Add(HalfLife)
	wednesday := tuesday.Add(HalfLife)
	first := Apply(0, 16, monday)
	second := Apply(0, 6, tuesday)
	if first <= second {
		t.Fatal("8 分应排在 6 分之前")
	}
	first = Apply(first, 6, tuesday)
	second = Apply(0, 16, tuesday)
	if first >= second {
		t.Fatal("同一时刻的 16 分应排在 14 分之前")
	}
	for _, test := range []struct {
		score float64
		at    time.Time
		want  float64
	}{{first, tuesday, 14}, {second, tuesday, 16}, {first, wednesday, 7}, {second, wednesday, 8}} {
		if got := Current(test.score, test.at); math.Abs(got-test.want) > 1e-9 {
			t.Fatalf("热度为 %g，期望 %g", got, test.want)
		}
	}
}

func TestNegativeDelta(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	first := Apply(0, 12, at)
	at = at.Add(HalfLife)
	if got := Current(Apply(first, -4, at), at); math.Abs(got-2) > 1e-9 {
		t.Fatalf("扣减后的热度为 %g，期望 2", got)
	}
	for _, delta := range []float64{-6, -10} {
		if score := Apply(first, delta, at); score != 0 {
			t.Fatalf("扣减到零后的排序分为 %g", score)
		}
	}
}
