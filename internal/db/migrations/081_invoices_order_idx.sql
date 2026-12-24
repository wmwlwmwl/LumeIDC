-- migrate:concurrent-index idx_invoices_order
-- 账单按订单查询与关联（订单/支付/优惠码/活动统计）。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_invoices_order ON invoices(order_id);
