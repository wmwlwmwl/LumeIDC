package db

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestConcurrentIndexMigrationDirective(t *testing.T) {
	name, body, ok := concurrentIndexMigration("-- migrate:concurrent-index idx_demo\n-- 注释\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON t(c);")
	if !ok || name != "idx_demo" || !strings.Contains(body, "CREATE INDEX CONCURRENTLY") {
		t.Fatalf("并发索引迁移解析失败: name=%q body=%q ok=%v", name, body, ok)
	}
	if _, _, ok := concurrentIndexMigration("CREATE INDEX idx_demo ON t(c);"); ok {
		t.Fatal("普通迁移不应被识别为并发索引迁移")
	}
	if _, _, ok := concurrentIndexMigration("-- migrate:concurrent-index bad name\nSELECT 1;"); ok {
		t.Fatal("非法索引名应被拒绝")
	}
}

// 需要真实 PG：设置 TEST_DATABASE_DSN 才运行
func TestMigrateCreatesTables(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("未设置 TEST_DATABASE_DSN，跳过")
	}
	d, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := Migrate(context.Background(), d, Migrations()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name IN ('users','admin_users','products','services','orders','invoices')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 6 {
		t.Fatalf("期望 6 张核心表，实际 %d", n)
	}
	var pricesets int
	if err := d.QueryRow(`SELECT count(*) FROM pricesets`).Scan(&pricesets); err != nil {
		t.Fatal(err)
	}
	if pricesets == 0 {
		t.Fatal("默认价格组未初始化")
	}
}
