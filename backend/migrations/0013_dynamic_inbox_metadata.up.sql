ALTER TABLE dynamic_inbox
  ADD COLUMN author_id BIGINT NOT NULL DEFAULT 0 COMMENT '动态发布者用户 ID' AFTER dynamic_id,
  ADD COLUMN dynamic_type TINYINT NOT NULL DEFAULT 0 COMMENT '动态类型（1 视频投稿，2 图文动态）' AFTER author_id,
  ADD COLUMN video_id BIGINT NULL DEFAULT NULL COMMENT '投稿动态对应的视频 ID，图文动态为空' AFTER dynamic_type;

UPDATE dynamic_inbox
SET
  author_id = COALESCE((SELECT user_id FROM dynamic_post WHERE id = dynamic_inbox.dynamic_id), 0),
  dynamic_type = COALESCE((SELECT dynamic_type FROM dynamic_post WHERE id = dynamic_inbox.dynamic_id), 0),
  video_id = (SELECT video_id FROM dynamic_post WHERE id = dynamic_inbox.dynamic_id)
WHERE author_id = 0 OR dynamic_type = 0;
