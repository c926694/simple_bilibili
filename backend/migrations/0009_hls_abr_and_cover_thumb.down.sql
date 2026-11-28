ALTER TABLE `video`
    DROP COLUMN `cover_thumb_url`;

ALTER TABLE `video_part`
    DROP COLUMN `hls_360p_url`,
    DROP COLUMN `hls_master_url`;
