CREATE TABLE comment_stat_outbox (
  id BIGINT NOT NULL COMMENT '评论统计增量事件 ID',
  video_id BIGINT NOT NULL COMMENT '关联的视频 ID',
  comment_delta BIGINT NOT NULL COMMENT '本次有效评论数量变化',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '待投递记录创建时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='评论统计增量待投递记录表';

ALTER TABLE comment ADD KEY idx_comment_video_hot
  (video_id, root_id, status, is_pinned DESC, like_count DESC, reply_count DESC, created_at DESC, id DESC);
