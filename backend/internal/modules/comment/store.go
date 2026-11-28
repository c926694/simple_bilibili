package comment

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"

	"simple_bilibili/backend/internal/mq"
	"simple_bilibili/backend/internal/pkg/errcode"
	"simple_bilibili/backend/internal/pkg/tx"
)

const columns = "id, video_id, user_id, root_id, parent_id, reply_to_user_id, content, like_count, reply_count, is_pinned, is_up_liked, created_at"

type Store struct{ db *sqlx.DB }

func NewStore(db *sqlx.DB) *Store { return &Store{db: db} }

func (s *Store) inTransaction(ctx context.Context, run func(context.Context) error) error {
	return tx.WithTx(ctx, s.db, run)
}

type commentVideo struct {
	ID      int64
	VideoID int64 `db:"video_id"`
}

func (s *Store) commentVideos(ctx context.Context, ids []int64) ([]commentVideo, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In("SELECT id, video_id FROM comment WHERE id IN (?)", ids)
	if err != nil {
		return nil, err
	}
	var rows []commentVideo
	err = sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...)
	return rows, err
}

func (s *Store) active(ctx context.Context, id int64, lock bool) (row, error) {
	query := "SELECT " + columns + " FROM comment WHERE id = ? AND status = 1"
	if lock {
		query += " FOR UPDATE"
	}
	var item row
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &item, query, id)
	if errors.Is(err, sql.ErrNoRows) {
		return row{}, errcode.CommentNotFound
	}
	return item, err
}

func (s *Store) roots(ctx context.Context, videoID int64, hot bool, p pagination) ([]row, error) {
	order := "is_pinned DESC, created_at DESC, id DESC"
	if hot {
		order = "is_pinned DESC, like_count DESC, reply_count DESC, created_at DESC, id DESC"
	}
	rows := []row{}
	err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, "SELECT "+columns+
		" FROM comment WHERE video_id = ? AND root_id = 0 AND status = 1 ORDER BY "+order+" LIMIT ? OFFSET ?",
		videoID, p.PageSize, p.offset())
	return rows, err
}

func (s *Store) totals(ctx context.Context, videoID int64) (int64, int64, error) {
	var total, all int64
	err := tx.Executor(ctx, s.db).QueryRowxContext(ctx, "SELECT COALESCE(SUM(root_id = 0),0), COUNT(*) FROM comment WHERE video_id = ? AND status = 1", videoID).Scan(&total, &all)
	return total, all, err
}

func (s *Store) replies(ctx context.Context, rootID int64, p pagination) ([]row, int64, error) {
	conn := tx.Executor(ctx, s.db)
	var total int64
	if err := sqlx.GetContext(ctx, conn, &total, "SELECT COUNT(*) FROM comment WHERE root_id = ? AND status = 1", rootID); err != nil {
		return nil, 0, err
	}
	rows := []row{}
	err := sqlx.SelectContext(ctx, conn, &rows, "SELECT "+columns+" FROM comment WHERE root_id = ? AND status = 1 ORDER BY created_at, id LIMIT ? OFFSET ?",
		rootID, p.PageSize, p.offset())
	return rows, total, err
}

func (s *Store) previews(ctx context.Context, rootIDs []int64) ([]row, error) {
	rows := []row{}
	if len(rootIDs) == 0 {
		return rows, nil
	}
	query, args, err := sqlx.In("SELECT "+columns+" FROM (SELECT "+columns+
		", ROW_NUMBER() OVER (PARTITION BY root_id ORDER BY created_at, id) AS preview_rank FROM comment"+
		" WHERE root_id IN (?) AND status = 1) AS ranked WHERE preview_rank <= 3 ORDER BY root_id, created_at, id", rootIDs)
	if err != nil {
		return nil, err
	}
	err = sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...)
	return rows, err
}

func (s *Store) reactions(ctx context.Context, userID int64, ids []int64) (map[int64]uint8, error) {
	result := make(map[int64]uint8, len(ids))
	if userID == 0 || len(ids) == 0 {
		return result, nil
	}
	var rows []struct {
		ID   int64 `db:"comment_id"`
		Kind uint8 `db:"reaction_type"`
	}
	query, args, err := sqlx.In("SELECT comment_id, reaction_type FROM comment_reaction WHERE user_id = ? AND comment_id IN (?)", userID, ids)
	if err != nil {
		return nil, err
	}
	if err := sqlx.SelectContext(ctx, tx.Executor(ctx, s.db), &rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row.Kind
	}
	return result, nil
}

func (s *Store) insert(ctx context.Context, r row) error {
	return s.exec(ctx, `INSERT INTO comment (id,video_id,user_id,root_id,parent_id,reply_to_user_id,content,created_at)
		VALUES (?,?,?,?,?,?,?,?)`, r.ID, r.VideoID, r.UserID, r.RootID, r.ParentID, r.ReplyToUserID, r.Content, r.CreatedAt)
}

func (s *Store) countNewReply(ctx context.Context, id int64) error {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "UPDATE comment SET reply_count = reply_count + 1 WHERE id = ? AND status = 1", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return errcode.CommentNotFound
	}
	return err
}

func (s *Store) decrementReplies(ctx context.Context, rootID int64) error {
	return s.exec(ctx, "UPDATE comment SET reply_count = GREATEST(reply_count - 1, 0) WHERE id = ? AND status = 1", rootID)
}

func (s *Store) deleteComment(ctx context.Context, id int64) (bool, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "UPDATE comment SET status = 2, is_pinned = 0 WHERE id = ? AND status = 1", id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *Store) deleteReplies(ctx context.Context, rootID int64) (int64, error) {
	result, err := tx.Executor(ctx, s.db).ExecContext(ctx, "UPDATE comment SET status = 2, is_pinned = 0 WHERE root_id = ? AND status = 1", rootID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) reaction(ctx context.Context, userID, commentID int64) (uint8, error) {
	var kind uint8
	err := sqlx.GetContext(ctx, tx.Executor(ctx, s.db), &kind, "SELECT reaction_type FROM comment_reaction WHERE comment_id = ? AND user_id = ?", commentID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return kind, err
}

func (s *Store) deleteReaction(ctx context.Context, userID, commentID int64) error {
	return s.exec(ctx, "DELETE FROM comment_reaction WHERE comment_id = ? AND user_id = ?", commentID, userID)
}

func (s *Store) upsertReaction(ctx context.Context, id, userID, commentID int64, kind uint8) error {
	return s.exec(ctx, `INSERT INTO comment_reaction (id,comment_id,user_id,reaction_type) VALUES (?,?,?,?) AS incoming
		ON DUPLICATE KEY UPDATE reaction_type = incoming.reaction_type`, id, commentID, userID, kind)
}

func (s *Store) setLikeState(ctx context.Context, id int64, likes int, upLiked bool) error {
	return s.exec(ctx, "UPDATE comment SET like_count = ?, is_up_liked = ? WHERE id = ?", likes, upLiked, id)
}

func (s *Store) clearOtherPins(ctx context.Context, videoID, id int64) error {
	return s.exec(ctx, "UPDATE comment SET is_pinned = 0 WHERE video_id = ? AND root_id = 0 AND status = 1 AND is_pinned = 1 AND id <> ?", videoID, id)
}

func (s *Store) setPinned(ctx context.Context, id int64, wanted bool) error {
	return s.exec(ctx, "UPDATE comment SET is_pinned = ? WHERE id = ?", wanted, id)
}

func (s *Store) saveDelta(ctx context.Context, id, videoID, delta int64) error {
	return s.exec(ctx, "INSERT INTO comment_stat_outbox (id,video_id,comment_delta) VALUES (?,?,?)", id, videoID, delta)
}

func (s *Store) pending(ctx context.Context) ([]mq.VideoStatDelta, error) {
	var events []mq.VideoStatDelta
	err := s.db.SelectContext(ctx, &events, "SELECT id, video_id, comment_delta FROM comment_stat_outbox ORDER BY id LIMIT 100")
	return events, err
}

func (s *Store) confirm(ctx context.Context, id int64) error {
	return s.exec(ctx, "DELETE FROM comment_stat_outbox WHERE id = ?", id)
}

func (s *Store) exec(ctx context.Context, query string, args ...any) error {
	_, err := tx.Executor(ctx, s.db).ExecContext(ctx, query, args...)
	return err
}
