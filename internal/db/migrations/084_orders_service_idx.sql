-- 续费/升级查询与 services 关联（现有部分索引只覆盖待支付升级单）。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_orders_service ON orders(service_id) WHERE service_id IS NOT NULL;
