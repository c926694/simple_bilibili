CREATE TABLE social_outbox (
  id BIGINT NOT NULL COMMENT '社交待投递事件 ID',
  topic VARCHAR(128) NOT NULL COMMENT '事件主题或配图清理指令',
  payload JSON NOT NULL COMMENT '事件或配图清理所需数据',
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '事件记录创建时间',
  PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='社交事件待投递记录表';

CREATE TABLE social_video_publication (
  video_id BIGINT NOT NULL COMMENT '已生成投稿动态的视频 ID',
  PRIMARY KEY (video_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='投稿动态生成记录表';

ALTER TABLE notification ADD KEY idx_notification_receiver_time (receiver_id, created_at DESC, id DESC);
ALTER TABLE dynamic_inbox ADD KEY idx_dynamic_inbox_post (dynamic_id);
