ALTER TABLE video
  ADD COLUMN scheduled_publish_at DATETIME(3) NULL COMMENT '作者预约的公开发布时间';

ALTER TABLE social_outbox
  ADD COLUMN deliver_at DATETIME(3) NULL COMMENT '消息预约投递时间，空值表示立即投递';
