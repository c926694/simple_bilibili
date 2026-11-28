package video

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/redis/go-redis/v9"

	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/pagination"
)

func (s *Service) Categories(ctx context.Context) ([]categoryListing, error) {
	return s.store.categories(ctx)
}

func (s *Service) List(ctx context.Context, filter listFilter) (videoPage, error) {
	var rows []video
	var total int64
	var err error
	if filter.Sort == pagination.Latest {
		rows, total, err = s.store.latest(ctx, filter)
	} else if filter.unfilteredPublic() {
		rows, total, err = s.scanRankedVideos(ctx, filter)
	} else {
		rows, total, err = s.rankedVideos(ctx, filter)
	}
	if err != nil {
		return videoPage{}, err
	}
	result := videoPage{Total: total, PageSize: filter.Size, HasMore: len(rows) > filter.Size}
	rows = rows[:min(len(rows), filter.Size)]
	// 当前页的作者、分区、统计与选集分别批量查询。
	result.Items, err = s.buildItems(ctx, rows, filter.Mine)
	if err != nil {
		return videoPage{}, err
	}
	if result.HasMore {
		// 游标沿用查询时的排序值，避免组装期间变化的统计值改变翻页位置。
		result.NextCursor, err = pagination.EncodeVideoCursor(pageCursor(filter, rows[len(rows)-1]))
	}
	return result, err
}

func (s *Service) Search(ctx context.Context, filter listFilter) (searchResult, error) {
	videos, err := s.List(ctx, filter)
	if err != nil {
		return searchResult{}, err
	}
	users, total, err := s.users.SearchPublicUsers(ctx, filter.Keyword, 0, filter.Size)
	if err != nil {
		return searchResult{}, err
	}
	return searchResult{Videos: videos, Users: userPage{Items: users, Total: total}}, nil
}

func (s *Service) buildItems(ctx context.Context, rows []video, withParts bool) ([]videoItem, error) {
	ids := make([]int64, 0, len(rows))
	var categoryIDs []int64
	for _, row := range rows {
		ids = append(ids, row.ID)
		if row.CategoryID != nil {
			categoryIDs = append(categoryIDs, int64(*row.CategoryID))
		}
	}
	authors, err := s.users.PublicSummariesByIDs(ctx, uniqueAuthorIDs(rows))
	if err != nil {
		return nil, err
	}
	categories, err := s.store.categoriesByIDs(ctx, categoryIDs)
	if err != nil {
		return nil, err
	}
	stats, err := s.store.statsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	categoryMap := make(map[int32]Category, len(categories))
	for _, cat := range categories {
		categoryMap[cat.ID] = cat
	}
	statMap := make(map[int64]statistic, len(stats))
	for _, stat := range stats {
		statMap[stat.VideoID] = stat
	}
	partMap := make(map[int64][]part)
	var tags map[int64][]string
	if withParts {
		parts, err := s.store.partsByVideoIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			partMap[p.VideoID] = append(partMap[p.VideoID], p)
		}
		tags, err = s.store.tagsByVideoIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
	}
	items := make([]videoItem, 0, len(rows))
	for _, row := range rows {
		item := videoItem{ID: row.ID, BVID: row.BVID, Title: row.Title, Description: row.Description,
			CoverURL: row.CoverURL, CoverThumbURL: row.CoverThumbURL,
			DurationSec: row.DurationSec, Status: row.Status, PublishedAt: row.PublishedAt, CreatedAt: row.CreatedAt,
			Stat: statMap[row.ID]}
		if withParts {
			parts := partMap[row.ID]
			if parts == nil {
				parts = []part{}
			}
			names := tags[row.ID]
			item.Parts, item.Tags = &parts, &names
		}
		if author, ok := authors[row.AuthorID]; ok {
			item.Author = &author
		}
		if row.CategoryID != nil {
			if cat, ok := categoryMap[*row.CategoryID]; ok {
				item.Category = &cat
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) DetailByCode(ctx context.Context, code string, viewer int64) (videoDetail, error) {
	// 共享缓存只收录可公开访问的详情。
	result := s.detailLoads.DoChan(code, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.publicDetail(loadCtx, code)
	})
	select {
	case <-ctx.Done():
		return videoDetail{}, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return videoDetail{}, loaded.Err
		}
		if detail := loaded.Val.(*videoDetail); detail != nil {
			return *detail, nil
		}
	}
	if viewer != 0 {
		row, err := s.store.byCode(ctx, code, false)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return videoDetail{}, err
		}
		if err == nil && row.AuthorID == viewer && row.Status != statusWithdrawn {
			return s.buildDetail(ctx, row)
		}
	}
	return videoDetail{}, errcode.VideoNotFound
}

func (s *Service) publicDetail(ctx context.Context, code string) (*videoDetail, error) {
	data, err := s.store.redis.Get(ctx, detailCacheKey(code)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	if err == nil {
		var detail *videoDetail
		if err := json.Unmarshal([]byte(data), &detail); err != nil {
			return nil, fmt.Errorf("读取视频详情缓存: %w", err)
		}
		return detail, nil
	}
	row, err := s.store.byCode(ctx, code, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var detail *videoDetail
	ttl := 15 * time.Second
	if err == nil && row.Status == statusPublished {
		value, err := s.buildDetail(ctx, row)
		if err != nil {
			return nil, err
		}
		detail = &value
		ttl = 3*time.Minute + time.Duration(rand.IntN(60))*time.Second
	}
	payload, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	if err := s.store.redis.Set(ctx, detailCacheKey(code), payload, ttl).Err(); err != nil {
		return nil, err
	}
	return detail, nil
}

func (s *Service) buildDetail(ctx context.Context, row video) (videoDetail, error) {
	// 详情沿用列表的作者与统计组装，并额外读取标签和选集。
	items, err := s.buildItems(ctx, []video{row}, false)
	if err != nil {
		return videoDetail{}, err
	}
	parts, err := s.store.partsByVideoIDs(ctx, []int64{row.ID})
	if err != nil {
		return videoDetail{}, err
	}
	tags, err := s.store.tagsByVideoIDs(ctx, []int64{row.ID})
	if err != nil {
		return videoDetail{}, err
	}
	return videoDetail{videoItem: items[0], Parts: parts, Tags: tags[row.ID]}, nil
}

func detailCacheKey(code string) string {
	return "video:detail:{" + code + "}"
}
