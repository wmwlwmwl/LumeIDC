-- migrate:concurrent-index idx_coupon_usages_order
-- 优惠码占用/释放按订单批量查询。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_coupon_usages_order ON coupon_usages(order_id);
