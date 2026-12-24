-- migrate:concurrent-index idx_notifications_user_id
-- 消息中心无分类筛选时按 id 倒序分页。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_notifications_user_id ON notifications(user_id, id DESC);
