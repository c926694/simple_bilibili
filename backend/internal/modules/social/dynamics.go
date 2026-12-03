package social

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/media"
)

const cleanupTopic = "cleanup_images"

type dynamicInput struct {
	Content   string   `json:"content"`
	ImageURLs []string `json:"image_urls"`
}

func (s *Service) CreateDynamic(ctx context.Context, owner int64, input dynamicInput) (DynamicItem, error) {
	authors, err := s.users.PublicSummariesByIDs(ctx, []int64{owner})
	if err != nil {
		return DynamicItem{}, err
	}
	author, ok := authors[owner]
	if !ok {
		return DynamicItem{}, errcode.UserNotFound
	}
	urls := make([]string, 0, len(input.ImageURLs))
	for _, value := range input.ImageURLs {
		public, err := media.PromoteOwnedImage(ctx, s.objects, "dynamics", owner, value)
		if errors.Is(err, media.ErrInvalidImage) {
			err = errcode.InvalidParams
		}
		if err != nil {
			return DynamicItem{}, s.discardPromotedImages(ctx, urls, err)
		}
		urls = append(urls, public)
	}
	payload, err := json.Marshal(urls)
	if err != nil {
		return DynamicItem{}, s.discardPromotedImages(ctx, urls, err)
	}
	row := dynamicRow{position: position{s.ids.Next(), time.Now().UTC().Truncate(time.Second)}, UserID: owner, Kind: 2, Content: input.Content, Images: payload}
	// 配图转正完成后，动态、收件箱和待投递事件一起提交。
	err = s.store.inTransaction(ctx, func(ctx context.Context) error {
		if err := s.store.insertDynamic(ctx, row); err != nil {
			return err
		}
		if err := s.store.insertInbox(ctx, row, []int64{owner}); err != nil {
			return err
		}
		return s.outbox.Enqueue(ctx, s.ids.Next(), mq.DynamicFanoutTopic,
			mq.DynamicFanoutEvent{DynamicID: row.ID, AuthorID: owner, PublishedAt: row.CreatedAt})
	})
	if err != nil {
		return DynamicItem{}, s.discardPromotedImages(ctx, urls, err)
	}
	s.notify()
	return DynamicItem{ID: row.ID, Type: row.Kind, Content: row.Content, ImageURLs: urls, CreatedAt: row.CreatedAt, Author: author}, nil
}

func (s *Service) discardPromotedImages(ctx context.Context, urls []string, cause error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(cause, s.removeImages(cleanup, urls))
}

func (s *Service) DeleteDynamic(ctx context.Context, owner, id int64) error {
	var urls []string
	var cleanupID int64
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		row, err := s.store.dynamic(ctx, id)
		if err != nil {
			return err
		}
		if row.UserID != owner {
			return errcode.Forbidden
		}
		deleted, err := s.store.deleteDynamic(ctx, id)
		if err != nil {
			return err
		}
		if !deleted {
			return errcode.DynamicNotFound
		}
		if err := s.store.deleteInboxEntries(ctx, id); err != nil {
			return err
		}
		if row.Kind == 2 && len(row.Images) > 0 {
			if err := json.Unmarshal(row.Images, &urls); err != nil {
				return err
			}
			if len(urls) > 0 {
				cleanupID = s.ids.Next()
				return s.outbox.Enqueue(ctx, cleanupID, cleanupTopic, urls)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if cleanupID != 0 {
		if err := s.removeImages(ctx, urls); err != nil {
			s.logger.WarnContext(ctx, "删除动态后安排配图清理", "error", err)
			s.notify()
			return nil
		}
		return s.outbox.Delete(ctx, cleanupID)
	}
	return nil
}

func (s *Service) removeImages(ctx context.Context, urls []string) error {
	var result error
	for _, value := range urls {
		if key, ok := media.PublicImageKey("dynamics", value); ok {
			result = errors.Join(result, s.objects.RemoveObject(ctx, key))
		}
	}
	return result
}

func (s *Service) dynamicItems(ctx context.Context, rows []dynamicRow) ([]DynamicItem, error) {
	userIDs := make([]int64, 0, len(rows))
	videoIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		userIDs = append(userIDs, row.UserID)
		if row.VideoID != nil {
			videoIDs = append(videoIDs, *row.VideoID)
		}
	}
	authors, err := s.summaries(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	videos, err := s.videos.SummariesByIDs(ctx, videoIDs)
	if err != nil {
		return nil, err
	}
	output := make([]DynamicItem, 0, len(rows))
	for _, row := range rows {
		author, ok := authors[row.UserID]
		if !ok {
			continue
		}
		item := DynamicItem{ID: row.ID, Type: row.Kind, Content: row.Content, ImageURLs: []string{}, CreatedAt: row.CreatedAt, Author: author}
		if row.Kind == 1 {
			if row.VideoID == nil {
				continue
			}
			summary, ok := videos[*row.VideoID]
			if !ok {
				continue
			}
			item.Video = toCard(summary)
		} else if len(row.Images) > 0 {
			if err := json.Unmarshal(row.Images, &item.ImageURLs); err != nil {
				return nil, err
			}
			if item.ImageURLs == nil {
				item.ImageURLs = []string{}
			}
		}
		output = append(output, item)
	}
	return output, nil
}

func toCard(s video.Summary) *videoCard {
	return &videoCard{ID: s.ID, BVID: s.BVID, Title: s.Title, Description: s.Description, CoverURL: s.CoverURL,
		DurationSec: s.DurationSec, PublishedAt: s.PublishedAt, Stat: s.Stat}
}

type candidate struct {
	position
	row *dynamicRow
}

func (s *Service) visible(ctx context.Context, p cursorPage, load func(*position) ([]candidate, error), allows func(dynamicRow) bool) ([]DynamicItem, error) {
	result := make([]DynamicItem, 0, p.Size+1)
	after := p.After
	for len(result) < p.Size+1 {
		rows, err := load(after)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		batch := make([]dynamicRow, 0, len(rows))
		for _, entry := range rows {
			if entry.row != nil && allows(*entry.row) {
				batch = append(batch, *entry.row)
			}
		}
		items, err := s.dynamicItems(ctx, batch)
		if err != nil {
			return nil, err
		}
		result = append(result, items[:min(len(items), p.Size+1-len(result))]...)
		last := rows[len(rows)-1].position
		after = &last
	}
	return result, nil
}

func (s *Service) postCandidates(ctx context.Context, authors []int64, kind uint8, after *position) ([]candidate, error) {
	rows, err := s.store.postBatch(ctx, authors, kind, after)
	if err != nil {
		return nil, err
	}
	result := make([]candidate, 0, len(rows))
	for i := range rows {
		result = append(result, candidate{rows[i].position, &rows[i]})
	}
	return result, nil
}

func (s *Service) inboxCandidates(ctx context.Context, viewer, author int64, kind uint8, allowsAuthor func(int64) bool, after *position) ([]candidate, error) {
	// 按接收者游标分批读取收件箱，并将作者与类型筛选下推至收件箱查询。
	entries, err := s.store.inboxBatch(ctx, viewer, author, kind, after)
	if err != nil {
		return nil, err
	}
	// 仅收集仍在关注中的图文动态 ID 回查 dynamic_post，视频动态直接复用收件箱中的 video_id。
	textIDs := make([]int64, 0, len(entries))
	for _, entry := range entries {
		if allowsAuthor(entry.AuthorID) && entry.Kind == 2 {
			textIDs = append(textIDs, entry.ID)
		}
	}
	rows, err := s.store.dynamicsByIDs(ctx, textIDs)
	if err != nil {
		return nil, err
	}
	lookup := make(map[int64]*dynamicRow, len(rows))
	for i := range rows {
		lookup[rows[i].ID] = &rows[i]
	}
	result := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		if !allowsAuthor(entry.AuthorID) {
			// 保留游标位点以便外层继续向后翻批。
			result = append(result, candidate{position: entry.position})
			continue
		}
		if entry.Kind == 1 {
			row := dynamicRow{position: entry.position, UserID: entry.AuthorID, Kind: entry.Kind, VideoID: entry.VideoID}
			result = append(result, candidate{position: entry.position, row: &row})
			continue
		}
		result = append(result, candidate{position: entry.position, row: lookup[entry.ID]})
	}
	return result, nil
}

func (s *Service) Feed(ctx context.Context, viewer, author int64, kind uint8, p cursorPage) (pageResult[DynamicItem], error) {
	// 查询当前用户关注的作者集合及其有效账号信息。
	following, err := s.store.followingIDs(ctx, viewer)
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	accounts, err := s.activeAccounts(ctx, following)
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	if author != 0 && author != viewer {
		if _, ok := accounts[author]; !ok {
			return dynamicPage(p, []DynamicItem{}, nil), nil
		}
	}
	var large []int64
	for id, row := range accounts {
		if (author == 0 || author == id) && row.Followers >= int64(s.threshold) {
			large = append(large, id)
		}
	}
	allowsAuthor := func(authorID int64) bool {
		_, follows := accounts[authorID]
		return authorID == viewer || follows
	}
	// 推模式读取收件箱（视频动态免查 dynamic_post，图文动态按需回查）；同时拉取达到粉丝阈值的作者动态。
	inbox, err := s.visible(ctx, p, func(after *position) ([]candidate, error) {
		return s.inboxCandidates(ctx, viewer, author, kind, allowsAuthor, after)
	}, func(dynamicRow) bool { return true })
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	merged := make(map[int64]DynamicItem, len(inbox))
	for _, item := range inbox {
		merged[item.ID] = item
	}
	for i := 0; i < len(large); i += 500 {
		chunk := large[i:min(i+500, len(large))]
		stream, err := s.visible(ctx, p, func(after *position) ([]candidate, error) { return s.postCandidates(ctx, chunk, kind, after) }, func(dynamicRow) bool { return true })
		if err != nil {
			return pageResult[DynamicItem]{}, err
		}
		for _, item := range stream {
			merged[item.ID] = item
		}
	}
	items := make([]DynamicItem, 0, len(merged))
	for _, item := range merged {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].ID > items[j].ID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	return dynamicPage(p, items, nil), nil
}

func (s *Service) UserDynamics(ctx context.Context, owner int64, kind uint8, p cursorPage) (pageResult[DynamicItem], error) {
	if _, err := s.users.SocialAccount(ctx, owner); err != nil {
		return pageResult[DynamicItem]{}, err
	}
	items, err := s.visible(ctx, p, func(after *position) ([]candidate, error) { return s.postCandidates(ctx, []int64{owner}, kind, after) }, func(dynamicRow) bool { return true })
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	total, err := s.countVisiblePosts(ctx, owner, kind)
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	return dynamicPage(p, items, &total), nil
}

func (s *Service) countVisiblePosts(ctx context.Context, owner int64, kind uint8) (int64, error) {
	var total int64
	if kind != 1 {
		var err error
		total, err = s.store.countTextPosts(ctx, owner)
		if err != nil {
			return 0, err
		}
	}
	if kind != 2 {
		ids, err := s.store.postedVideoIDs(ctx, owner)
		if err != nil {
			return 0, err
		}
		for i := 0; i < len(ids); i += 500 {
			visible, err := s.videos.PublishedIDs(ctx, ids[i:min(i+500, len(ids))])
			if err != nil {
				return 0, err
			}
			total += int64(len(visible))
		}
	}
	return total, nil
}

func dynamicPage(p cursorPage, items []DynamicItem, total *int64) pageResult[DynamicItem] {
	more := p.more(len(items))
	items = items[:min(len(items), p.Size)]
	result := pageResult[DynamicItem]{Items: items, Total: total, PageSize: p.Size, HasMore: more}
	if more {
		last := items[len(items)-1]
		result.NextCursor = nextCursor(p, position{last.ID, last.CreatedAt}, true)
	}
	return result
}

func (s *Service) ensureVideoDynamic(ctx context.Context, event mq.DynamicFanoutEvent) (int64, error) {
	var id int64
	err := s.store.inTransaction(ctx, func(ctx context.Context) error {
		// 永久保留首次发布记录，用户删除投稿动态后，重投不会重新创建。
		inserted, err := s.store.recordVideoPublication(ctx, event.VideoID)
		if err != nil {
			return err
		}
		if !inserted {
			id, err = s.store.dynamicIDByVideo(ctx, event.VideoID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if event.PublishedAt.IsZero() {
			return fmt.Errorf("视频 %d 缺少发布时间", event.VideoID)
		}
		row := dynamicRow{position: position{s.ids.Next(), event.PublishedAt}, UserID: event.AuthorID, Kind: 1, VideoID: &event.VideoID}
		if err := s.store.insertDynamic(ctx, row); err != nil {
			return err
		}
		if err := s.store.insertInbox(ctx, row, []int64{row.UserID}); err != nil {
			return err
		}
		id = row.ID
		return nil
	})
	return id, err
}
