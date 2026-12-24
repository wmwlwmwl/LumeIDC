-- 补充高频关联/过滤字段的索引：
-- 1) invoices.order_id：账单按订单查询与关联（订单/支付/优惠码/活动统计）。
-- 2) services.order_id：后台订单列表、用户账单列表、退款插件按订单查服务。
-- 3) fulfillment_jobs(service_id, status)：履约队列、生命周期、后台服务列表、通知中心按服务过滤。
-- 4) orders.service_id：续费/升级查询与 services 关联（现有部分索引只覆盖待支付升级单）。
-- 5) coupon_usages.order_id：优惠码占用/释放按订单批量查询。
-- 6) notifications(user_id, id DESC)：消息中心无分类筛选时按 id 倒序分页。
CREATE INDEX IF NOT EXISTS idx_invoices_order ON invoices(order_id);
CREATE INDEX IF NOT EXISTS idx_services_order ON services(order_id);
CREATE INDEX IF NOT EXISTS idx_fulfillment_jobs_service ON fulfillment_jobs(service_id, status);
CREATE INDEX IF NOT EXISTS idx_orders_service ON orders(service_id) WHERE service_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_coupon_usages_order ON coupon_usages(order_id);
CREATE INDEX IF NOT EXISTS idx_notifications_user_id ON notifications(user_id, id DESC);
