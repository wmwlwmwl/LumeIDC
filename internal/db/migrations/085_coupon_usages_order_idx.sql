-- 优惠码占用/释放按订单批量查询。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_coupon_usages_order ON coupon_usages(order_id);
