-- 履约队列、生命周期、后台服务列表、通知中心按服务过滤。
-- 大表上线前建议先手动执行 CREATE INDEX CONCURRENTLY，避免建索引期间阻塞写入。
CREATE INDEX IF NOT EXISTS idx_fulfillment_jobs_service ON fulfillment_jobs(service_id, status);
