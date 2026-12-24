-- 后台订单列表、用户账单列表、退款插件按订单查服务。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_services_order ON services(order_id);
