package social

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/modules/video"
	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/media"
	"simple_bilibili/backend/internal/pkg/tx"
)

const dynamicColumns = "id, user_id, dynamic_type, video_id, COALESCE(content,'') AS content, image_urls, created_at"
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
	err = tx.WithTx(ctx, s.store.db, func(ctx context.Context) error {
		if err := s.store.insertDynamic(ctx, row); err != nil {
			return err
		}
		if err := s.store.insertInbox(ctx, row, []int64{owner}); err != nil {
			return err
		}
		return mq.EnqueueSocial(ctx, tx.Executor(ctx, s.store.db), s.ids.Next(), mq.DynamicFanoutTopic,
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
	err := tx.WithTx(ctx, s.store.db, func(ctx context.Context) error {
		row, err := s.store.dynamic(ctx, id)
		if err != nil {
			return err
		}
		if row.UserID != owner {
			return errcode.Forbidden
		}
		result, err := tx.Executor(ctx, s.store.db).ExecContext(ctx, "DELETE FROM dynamic_post WHERE id = ?", id)
		if err != nil {
			return err
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if deleted == 0 {
			return errcode.DynamicNotFound
		}
		if err := s.store.exec(ctx, "DELETE FROM dynamic_inbox WHERE dynamic_id = ?", id); err != nil {
			return err
		}
		if row.Kind == 2 && len(row.Images) > 0 {
			if err := json.Unmarshal(row.Images, &urls); err != nil {
				return err
			}
			if len(urls) > 0 {
				cleanupID = s.ids.Next()
				return mq.EnqueueSocial(ctx, tx.Executor(ctx, s.store.db), cleanupID, cleanupTopic, urls)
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
		return s.store.exec(ctx, "DELETE FROM social_outbox WHERE id = ?", cleanupID)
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

func (s *Store) insertDynamic(ctx context.Context, row dynamicRow) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, `INSERT INTO dynamic_post (id,user_id,dynamic_type,video_id,content,image_urls,created_at)
 VALUES (?,?,?,?,?,?,?)`, row.ID, row.UserID, row.Kind, row.VideoID, row.Content, row.Images, row.CreatedAt)
	return err
}

func (s *Store) dynamic(ctx context.Context, id int64) (dynamicRow, error) {
	var row dynamicRow
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &row, "SELECT "+dynamicColumns+" FROM dynamic_post WHERE id = ?", id)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errcode.DynamicNotFound
	}
	return row, err
}

func (s *Store) insertInbox(ctx context.Context, row dynamicRow, receivers []int64) error {
	if len(receivers) == 0 {
		return nil
	}
	query := "INSERT IGNORE INTO dynamic_inbox (receiver_id,dynamic_id,published_at) VALUES " + strings.TrimSuffix(strings.Repeat("(?,?,?),", len(receivers)), ",")
	args := make([]any, 0, len(receivers)*3)
	for _, id := range receivers {
		args = append(args, id, row.ID, row.CreatedAt)
	}
	return s.exec(ctx, query, args...)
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

func (s *Store) postBatch(ctx context.Context, authors []int64, kind uint8, after *position) ([]candidate, error) {
	if len(authors) == 0 {
		return nil, nil
	}
	where, args := seek(" WHERE user_id IN (?)", "created_at", "id", []any{authors}, after)
	if kind != 0 {
		where += " AND dynamic_type = ?"
		args = append(args, kind)
	}
	query, args, err := sqlx.In("SELECT "+dynamicColumns+" FROM dynamic_post FORCE INDEX (idx_dynamic_post_user_time)"+
		where+" ORDER BY created_at DESC, id DESC LIMIT 64", args...)
	if err != nil {
		return nil, err
	}
	var rows []dynamicRow
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	result := make([]candidate, 0, len(rows))
	for _, row := range rows {
		result = append(result, candidate{row.position, &row})
	}
	return result, nil
}

func (s *Store) inboxBatch(ctx context.Context, viewer int64, after *position) ([]candidate, error) {
	where, args := seek(" WHERE receiver_id = ?", "published_at", "dynamic_id", []any{viewer}, after)
	var entries []position
	if err := s.db.SelectContext(ctx, &entries, "SELECT dynamic_id AS id, published_at AS created_at FROM dynamic_inbox"+
		where+" ORDER BY published_at DESC, dynamic_id DESC LIMIT 64", args...); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	var rows []dynamicRow
	if err := s.byIDs(ctx, &rows, "SELECT "+dynamicColumns+" FROM dynamic_post WHERE id IN (?)", ids); err != nil {
		return nil, err
	}
	lookup := make(map[int64]*dynamicRow, len(rows))
	for _, row := range rows {
		lookup[row.ID] = &row
	}
	result := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		result = append(result, candidate{entry, lookup[entry.ID]})
	}
	return result, nil
}

func (s *Service) Feed(ctx context.Context, viewer, author int64, kind uint8, p cursorPage) (pageResult[DynamicItem], error) {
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
	// 收件箱只保留现在仍关注的作者；同时读取达到阈值的作者的原始动态。
	inbox, err := s.visible(ctx, p, func(after *position) ([]candidate, error) { return s.store.inboxBatch(ctx, viewer, after) }, func(row dynamicRow) bool {
		_, follows := accounts[row.UserID]
		return (row.UserID == viewer || follows) && (author == 0 || author == row.UserID) && (kind == 0 || kind == row.Kind)
	})
	if err != nil {
		return pageResult[DynamicItem]{}, err
	}
	merged := make(map[int64]DynamicItem, len(inbox))
	for _, item := range inbox {
		merged[item.ID] = item
	}
	for i := 0; i < len(large); i += 500 {
		chunk := large[i:min(i+500, len(large))]
		stream, err := s.visible(ctx, p, func(after *position) ([]candidate, error) { return s.store.postBatch(ctx, chunk, kind, after) }, func(dynamicRow) bool { return true })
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
	items, err := s.visible(ctx, p, func(after *position) ([]candidate, error) { return s.store.postBatch(ctx, []int64{owner}, kind, after) }, func(dynamicRow) bool { return true })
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
		if err := s.store.db.GetContext(ctx, &total, "SELECT COUNT(*) FROM dynamic_post WHERE user_id = ? AND dynamic_type = 2", owner); err != nil {
			return 0, err
		}
	}
	if kind != 2 {
		var ids []int64
		if err := s.store.db.SelectContext(ctx, &ids, "SELECT video_id FROM dynamic_post WHERE user_id = ? AND dynamic_type = 1 AND video_id IS NOT NULL", owner); err != nil {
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
	err := tx.WithTx(ctx, s.store.db, func(ctx context.Context) error {
		conn := tx.Executor(ctx, s.store.db)
		// 永久保留首次发布记录，用户删除投稿动态后，重投不会重新创建。
		res, err := conn.ExecContext(ctx, "INSERT IGNORE INTO social_video_publication (video_id) VALUES (?)", event.VideoID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			err := sqlx.GetContext(ctx, conn, &id, "SELECT id FROM dynamic_post WHERE video_id = ?", event.VideoID)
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
