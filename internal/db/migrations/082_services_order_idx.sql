-- migrate:concurrent-index idx_services_order
-- 后台订单列表、用户账单列表、退款插件按订单查服务。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_services_order ON services(order_id);
