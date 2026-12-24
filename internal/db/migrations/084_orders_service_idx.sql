-- migrate:concurrent-index idx_orders_service
-- 续费/升级查询与 services 关联（现有部分索引只覆盖待支付升级单）。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_service ON orders(service_id) WHERE service_id IS NOT NULL;
