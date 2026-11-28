ALTER TABLE notification DROP KEY idx_notification_receiver_time;
ALTER TABLE dynamic_inbox DROP KEY idx_dynamic_inbox_post;
DROP TABLE IF EXISTS social_video_publication;
DROP TABLE IF EXISTS social_outbox;
