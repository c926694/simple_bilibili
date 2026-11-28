package comment

import "context"

func (s *Service) VideoIDsByCommentIDs(ctx context.Context, ids []int64) (map[int64]int64, error) {
	result := make(map[int64]int64, len(ids))
	rows, err := s.store.commentVideos(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row.VideoID
	}
	return result, nil
}
