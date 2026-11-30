UPDATE video_stat SET hot_score = 0 WHERE hot_score <> 0;

ALTER TABLE video_stat MODIFY COLUMN hot_score DOUBLE NOT NULL DEFAULT 0
  COMMENT '互动半衰期的对数排序分，零表示暂无热度';
