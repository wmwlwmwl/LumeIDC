-- migrate:concurrent-index idx_fulfillment_jobs_service
-- 履约队列、生命周期、后台服务列表、通知中心按服务过滤。
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_fulfillment_jobs_service ON fulfillment_jobs(service_id, status);
