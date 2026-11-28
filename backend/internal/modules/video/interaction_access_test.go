package video

import (
	"encoding/json"
	"log/slog"
	"slices"
	"testing"
)

func TestReadCachedSummaries(t *testing.T) {
	service := &Service{logger: slog.New(slog.DiscardHandler)}
	item := Summary{ID: 1, Status: statusPublished, Title: "摘要"}
	payload, err := json.Marshal(cachedSummary{Video: item, HotScore: 12.5, StatVideoID: 1})
	if err != nil {
		t.Fatal(err)
	}
	result := make(map[int64]Summary)
	misses := service.readCachedSummaries(t.Context(), []int64{1, 2, 3, 4}, []any{string(payload), nil, "{", string(payload)}, result)
	if !slices.Equal(misses, []int64{2, 3, 4}) || len(result) != 1 ||
		result[1].Title != item.Title || result[1].Stat.HotScore != 12.5 || result[1].Stat.VideoID != 1 {
		t.Fatalf("摘要读取结果为 %v，未命中 %v", result, misses)
	}
}
