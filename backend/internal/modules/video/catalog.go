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
	if filter.Mine || filter.Keyword != "" || filter.AuthorID != 0 || filter.Cursor != nil {
		return s.queryList(ctx, filter)
	}
	key := publicListKey(filter.CategoryID)
	field := fmt.Sprintf("%s:%d", filter.Sort, filter.Size)
	result := s.listLoads.DoChan(key+":"+field, func() (any, error) {
		// 一个请求取消时，同一首屏的其他请求仍可等待回源。
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.cachedPublicList(loadCtx, filter, key, field)
	})
	select {
	case <-ctx.Done():
		return videoPage{}, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return videoPage{}, loaded.Err
		}
		return loaded.Val.(videoPage), nil
	}
}

func publicListKey(categoryID int32) string {
	return fmt.Sprintf("video:list:first:{%d}", categoryID)
}

func (s *Service) cachedPublicList(ctx context.Context, filter listFilter, key, field string) (videoPage, error) {
	var page videoPage
	data, err := s.store.redis.HGet(ctx, key, field).Bytes()
	if err == nil {
		err = json.Unmarshal(data, &page)
	}
	s.metrics.RecordCacheLookup("video_list", err == nil)
	if err == nil {
		return page, nil
	}
	if !errors.Is(err, redis.Nil) {
		s.logger.WarnContext(ctx, "读取公共首屏缓存", "key", key, "field", field, "error", err)
	}
	page, err = s.queryList(ctx, filter)
	if err != nil {
		return videoPage{}, err
	}
	payload, err := json.Marshal(page)
	if err == nil {
		// 排序和页大小各自过期，同一分区的首屏可通过一次删除失效。
		_, err = s.store.redis.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, key, field, payload)
			pipe.HExpire(ctx, key, 15*time.Second, field)
			return nil
		})
	}
	if err != nil {
		s.logger.WarnContext(ctx, "写入公共首屏缓存", "key", key, "field", field, "error", err)
	}
	return page, nil
}

func (s *Service) invalidatePublicLists(ctx context.Context, before, after video) {
	if before.Status != statusPublished && after.Status != statusPublished {
		return
	}
	keys := []string{publicListKey(0)}
	if before.Status == statusPublished && before.CategoryID != nil {
		keys = append(keys, publicListKey(*before.CategoryID))
	}
	if after.Status == statusPublished && after.CategoryID != nil &&
		(before.Status != statusPublished || before.CategoryID == nil || *after.CategoryID != *before.CategoryID) {
		keys = append(keys, publicListKey(*after.CategoryID))
	}
	// 删除失败时，旧首屏仍按字段有效期过期。
	if err := s.store.redis.Del(ctx, keys...).Err(); err != nil {
		s.logger.WarnContext(ctx, "删除公共首屏缓存", "error", err)
	}
	if err := s.syncHotRankVisibility(ctx, before, after); err != nil {
		s.logger.WarnContext(ctx, "更新稿件热榜状态", "video_id", max(before.ID, after.ID), "error", err)
	}
}

func (s *Service) queryList(ctx context.Context, filter listFilter) (videoPage, error) {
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
		tags, err = s.tagsByVideoIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
	}
	items := make([]videoItem, 0, len(rows))
	for _, row := range rows {
		item := videoItem{ID: row.ID, BVID: row.BVID, Title: row.Title, Description: row.Description,
			CoverURL: row.CoverURL, CoverThumbURL: row.CoverThumbURL,
			DurationSec: row.DurationSec, Status: row.Status, PublishedAt: row.PublishedAt, ScheduledPublishAt: row.ScheduledPublishAt, CreatedAt: row.CreatedAt,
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
	s.metrics.RecordCacheLookup("video_detail", err == nil)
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

func (s *Service) tagsByVideoIDs(ctx context.Context, videoIDs []int64) (map[int64][]string, error) {
	// 保留视频标签的关联顺序，缺少标签的视频返回空列表。
	links, err := s.store.tagLinks(ctx, videoIDs)
	if err != nil {
		return nil, err
	}
	tagIDs := make([]int64, 0, len(links))
	for _, link := range links {
		tagIDs = append(tagIDs, link.TagID)
	}
	rows, err := s.store.tagsByIDs(ctx, tagIDs)
	if err != nil {
		return nil, err
	}
	names := make(map[int64]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	result := make(map[int64][]string, len(videoIDs))
	for _, id := range videoIDs {
		result[id] = []string{}
	}
	for _, link := range links {
		if name, exists := names[link.TagID]; exists {
			result[link.VideoID] = append(result[link.VideoID], name)
		}
	}
	return result, nil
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
	tags, err := s.tagsByVideoIDs(ctx, []int64{row.ID})
	if err != nil {
		return videoDetail{}, err
	}
	return videoDetail{videoItem: items[0], Parts: parts, Tags: tags[row.ID]}, nil
}

func detailCacheKey(code string) string {
	return "video:detail:{" + code + "}"
}
