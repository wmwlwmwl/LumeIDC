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

func TestNormalizeIndexDef(t *testing.T) {
	cases := []struct {
		name      string
		migration string
		existing  string
		wantSame  bool
	}{
		{
			name:      "普通索引",
			migration: "-- 注释\nCREATE INDEX CONCURRENTLY IF NOT EXISTS idx_invoices_order ON invoices(order_id);",
			existing:  "CREATE INDEX idx_invoices_order ON public.invoices USING btree (order_id)",
			wantSame:  true,
		},
		{
			name:      "部分索引",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_service ON orders(service_id) WHERE service_id IS NOT NULL;",
			existing:  "CREATE INDEX idx_orders_service ON public.orders USING btree (service_id) WHERE (service_id IS NOT NULL)",
			wantSame:  true,
		},
		{
			name:      "排序列",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_notifications_user_id ON notifications(user_id, id DESC);",
			existing:  "CREATE INDEX idx_notifications_user_id ON public.notifications USING btree (user_id, id DESC)",
			wantSame:  true,
		},
		{
			name:      "定义不同",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_service ON orders(service_id);",
			existing:  "CREATE INDEX idx_orders_service ON public.orders USING btree (status)",
			wantSame:  false,
		},
		{
			name:      "谓词括号分组不同",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON t(a) WHERE (p OR q) AND r;",
			existing:  "CREATE INDEX idx_demo ON public.t USING btree (a) WHERE (p OR (q AND r))",
			wantSame:  false,
		},
		{
			name:      "字符串字面量大小写不同",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON t(a) WHERE status = 'Paid';",
			existing:  "CREATE INDEX idx_demo ON public.t USING btree (a) WHERE (status = 'paid')",
			wantSame:  false,
		},
		{
			name:      "带引号的 schema 前缀",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON invoices(order_id);",
			existing:  `CREATE INDEX idx_demo ON "TenantA".invoices USING btree (order_id)`,
			wantSame:  true,
		},
		{
			name:      "带引号的其他 schema 前缀不匹配",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON invoices(order_id);",
			existing:  `CREATE INDEX idx_demo ON "TenantB".invoices USING btree (order_id)`,
			wantSame:  false,
		},
		{
			name:      "块注释紧邻 token",
			migration: "CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON invoices(order_id) WHERE x/*c*/IS NULL;",
			existing:  "CREATE INDEX idx_demo ON public.invoices USING btree (order_id) WHERE (x IS NULL)",
			wantSame:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema := "public"
			if tc.name == "带引号的 schema 前缀" || tc.name == "带引号的其他 schema 前缀不匹配" {
				schema = "TenantA"
			}
			got := normalizeIndexDef(tc.migration, schema) == normalizeIndexDef(tc.existing, schema)
			if got != tc.wantSame {
				t.Fatalf("定义比较结果不符: got=%v want=%v", got, tc.wantSame)
			}
		})
	}
}

func TestConcurrentIndexTable(t *testing.T) {
	cases := []struct {
		sql  string
		want string
	}{
		{"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON invoices(order_id);", "invoices"},
		{"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON public.invoices(order_id);", "public.invoices"},
		{`CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON "TenantA".invoices(order_id);`, `"TenantA".invoices`},
		{"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON ONLY invoices(order_id);", "invoices"},
		{"CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_demo ON/*c*/invoices(order_id);", "invoices"},
	}
	for _, tc := range cases {
		got, ok := concurrentIndexTable(tc.sql)
		if !ok || got != tc.want {
			t.Fatalf("目标表解析不符: got=%q ok=%v want=%q", got, ok, tc.want)
		}
	}
}

func TestStripSQLCommentsKeepsStringLiterals(t *testing.T) {
	in := "SELECT '-- keep\n-- keep too';\n-- drop\nSELECT 2; /* drop block */"
	got := stripSQLComments(in)
	if !strings.Contains(got, "-- keep\n-- keep too") {
		t.Fatalf("字符串字面量中的注释内容被改写: %q", got)
	}
	if strings.Contains(got, "-- drop") || strings.Contains(got, "drop block") {
		t.Fatalf("字符串外的注释未剥离: %q", got)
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
