-- 消息中心无分类筛选时按 id 倒序分页。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_notifications_user_id ON notifications(user_id, id DESC);
