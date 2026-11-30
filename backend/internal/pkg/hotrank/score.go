package hotrank

import (
	"math"
	"time"
)

const HalfLife = 24 * time.Hour

func elapsedHalfLives(at time.Time) float64 {
	return float64(at.UnixMilli()) / float64(HalfLife.Milliseconds())
}

// 排序分保存累计折算值的 log2。零表示没有正热度。
func Apply(score, delta float64, at time.Time) float64 {
	if delta == 0 {
		return score
	}
	incoming := math.Log2(math.Abs(delta)) + elapsedHalfLives(at)
	if delta > 0 {
		if score == 0 {
			return incoming
		}
		return max(score, incoming) + math.Log1p(math.Exp2(-math.Abs(score-incoming)))/math.Ln2
	}
	if score <= incoming {
		return 0
	}
	// 接近抵消时用 Expm1 保留两项相减后的精度。
	return score + math.Log2(-math.Expm1((incoming-score)*math.Ln2))
}

func Current(score float64, at time.Time) float64 {
	if score == 0 {
		return 0
	}
	return math.Exp2(score - elapsedHalfLives(at))
}
