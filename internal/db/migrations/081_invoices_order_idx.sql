-- 账单按订单查询与关联（订单/支付/优惠码/活动统计）。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_invoices_order ON invoices(order_id);
