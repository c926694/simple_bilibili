package video

import "context"

type Stats = statistic

type NotificationVideo struct {
	ID       int64  `db:"id"`
	BVID     string `db:"bv_id"`
	Title    string `db:"title"`
	CoverURL string `db:"cover_url"`
}

func (s *Service) NotificationVideosByIDs(ctx context.Context, ids []int64) (map[int64]NotificationVideo, error) {
	rows, err := s.store.notificationVideos(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[int64]NotificationVideo, len(rows))
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}
