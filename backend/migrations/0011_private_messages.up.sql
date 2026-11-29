CREATE TABLE private_conversation (
  id BIGINT NOT NULL COMMENT '会话主键',
  lower_user_id BIGINT NOT NULL COMMENT '会话参与者中较小的用户 ID',
  upper_user_id BIGINT NOT NULL COMMENT '会话参与者中较大的用户 ID',
  lower_read_id BIGINT NOT NULL DEFAULT 0 COMMENT '较小用户 ID 对应的已读位置',
  upper_read_id BIGINT NOT NULL DEFAULT 0 COMMENT '较大用户 ID 对应的已读位置',
  last_message_id BIGINT NOT NULL DEFAULT 0 COMMENT '会话最后一条消息 ID',
  updated_at DATETIME(3) NOT NULL COMMENT '最近发送消息的时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_private_conversation_pair (lower_user_id, upper_user_id),
  KEY idx_private_conversation_lower (lower_user_id, last_message_id),
  KEY idx_private_conversation_upper (upper_user_id, last_message_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='用户一对一私信会话';

CREATE TABLE private_message (
  id BIGINT NOT NULL COMMENT '私信主键',
  conversation_id BIGINT NOT NULL COMMENT '所属会话 ID',
  sender_id BIGINT NOT NULL COMMENT '发送者用户 ID',
  client_message_id VARCHAR(64) COLLATE utf8mb4_0900_bin NOT NULL COMMENT '客户端重试使用的消息标识',
  content VARCHAR(1000) NOT NULL COMMENT '私信正文',
  created_at DATETIME(3) NOT NULL COMMENT '发送时间',
  PRIMARY KEY (id),
  UNIQUE KEY uk_private_message_request (conversation_id, sender_id, client_message_id),
  KEY idx_private_message_history (conversation_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='一对一文字私信';
