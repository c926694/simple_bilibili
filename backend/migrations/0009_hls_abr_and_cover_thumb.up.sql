ALTER TABLE `video_part`
    ADD COLUMN `hls_master_url` VARCHAR(512) NULL COMMENT 'HLS 自适应多码率主播放列表相对路径' AFTER `raw_object_key`,
    ADD COLUMN `hls_360p_url` VARCHAR(512) NULL COMMENT '360P 低码率 HLS 播放列表相对路径' AFTER `hls_480p_url`;

ALTER TABLE `video`
    ADD COLUMN `cover_thumb_url` VARCHAR(512) NOT NULL DEFAULT '' COMMENT '列表卡片使用的压缩封面缩略图相对路径（WebP）' AFTER `cover_url`;
