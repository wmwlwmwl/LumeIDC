package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// 连接池上限为固定常量。ponytail: 单二进制单机部署足够；多实例部署需改为配置项。
const (
	maxOpenConns    = 25
	maxIdleConns    = 25
	connMaxLifetime = 30 * time.Minute
	connMaxIdleTime = 5 * time.Minute
)

func Open(dsn string) (*sql.DB, error) {
	d, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	// 不设上限时 pgx 默认 MaxIdle=2，高峰会频繁重建连接。
	d.SetMaxOpenConns(maxOpenConns)
	d.SetMaxIdleConns(maxIdleConns)
	d.SetConnMaxLifetime(connMaxLifetime)
	d.SetConnMaxIdleTime(connMaxIdleTime)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, fmt.Errorf("数据库连接失败: %w", err)
	}
	return d, nil
}

// Migrate applies embedded migration files in order. schema_migrations tracks applied versions.
// Uses advisory lock to prevent concurrent migrations.
// 核心迁移 version 键保持裸文件名（兼容已部署库）。
func Migrate(ctx context.Context, d *sql.DB, migrations fs.FS) error {
	return migrate(ctx, d, migrations, "")
}

// MigratePrefixed 以 prefix 隔离 version 命名空间，供插件迁移使用。
// version 键为 "{prefix}/{文件名}"，避免插件与核心、插件之间同名文件冲突。
func MigratePrefixed(ctx context.Context, d *sql.DB, migrations fs.FS, prefix string) error {
	return migrate(ctx, d, migrations, strings.TrimSuffix(prefix, "/"))
}

func migrate(ctx context.Context, d *sql.DB, migrations fs.FS, prefix string) error {
	// 会话级 advisory lock 必须绑定专用连接：连接池上执行时加锁/解锁会落到不同连接，
	// 解锁无效且锁残留后其他实例永远报"另一个迁移进程正在运行"。
	conn, err := d.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败: %w", err)
	}
	defer conn.Close()
	var gotLock bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext('lumeidc_migrate'))`).Scan(&gotLock); err != nil {
		return fmt.Errorf("获取迁移锁失败: %w", err)
	}
	if !gotLock {
		return fmt.Errorf("另一个迁移进程正在运行")
	}
	// 解锁同样要绑定专用连接，且失败时必须让连接作废：手动解锁落空（如报错/超时）
	// 时若把仍持有锁的连接归还连接池，后续任何迁移尝试都会一直得到
	// 「另一个迁移进程正在运行」。ErrBadConn 让 database/sql 真正关掉会话，
	// 会话断开即由 PostgreSQL 释放 advisory lock。
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanup, `SELECT pg_advisory_unlock(hashtext('lumeidc_migrate'))`); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()

	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		version := name
		if prefix != "" {
			version = prefix + "/" + name
		}
		var exists bool
		if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		b, err := fs.ReadFile(migrations, name)
		if err != nil {
			return err
		}
		if indexName, body, ok := concurrentIndexMigration(string(b)); ok {
			if err := runConcurrentIndexMigration(ctx, conn, version, indexName, body); err != nil {
				return err
			}
			continue
		}
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(b)); err != nil {
			tx.Rollback()
			return fmt.Errorf("迁移 %s 失败: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, version); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("迁移 %s 提交失败: %w", version, err)
		}
	}
	return nil
}

const concurrentIndexDirective = "-- migrate:concurrent-index "

// concurrentIndexMigration 解析并发建索引迁移：首行 `-- migrate:concurrent-index <索引名>`，
// 其余内容为单条 CREATE INDEX CONCURRENTLY 语句。此类迁移不能在事务内执行。
func concurrentIndexMigration(sqlText string) (indexName, body string, ok bool) {
	first, rest, found := strings.Cut(sqlText, "\n")
	line := strings.TrimSpace(first)
	if !strings.HasPrefix(line, concurrentIndexDirective) {
		return "", "", false
	}
	indexName = strings.TrimSpace(strings.TrimPrefix(line, concurrentIndexDirective))
	if indexName == "" || strings.ContainsAny(indexName, " \t;") || !found {
		return "", "", false
	}
	return indexName, strings.TrimSpace(rest), true
}

// runConcurrentIndexMigration 在事务外执行并发建索引，并拒绝把残留的无效索引或
// 同名但定义不同的索引记为已完成；中断留下的无效索引会按 PostgreSQL 建议删除后重建。
func runConcurrentIndexMigration(ctx context.Context, conn *sql.Conn, version, indexName, body string) error {
	tableRef, ok := concurrentIndexTable(body)
	if !ok {
		return fmt.Errorf("无法解析迁移 %s 的目标表", version)
	}
	var schema string
	if err := conn.QueryRowContext(ctx,
		`SELECT n.nspname
		 FROM pg_class c
		 JOIN pg_namespace n ON n.oid=c.relnamespace
		 WHERE c.oid = to_regclass($1)`, tableRef).Scan(&schema); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("迁移 %s 的目标表 %s 不存在", version, tableRef)
		}
		return fmt.Errorf("解析迁移 %s 的目标表 %s 失败: %w", version, tableRef, err)
	}
	expectedDef := normalizeIndexDef(body, schema)

	var relkind string
	var valid sql.NullBool
	var existingDef sql.NullString
	err := conn.QueryRowContext(ctx,
		`SELECT c.relkind::text, i.indisvalid, pg_get_indexdef(i.indexrelid)
		 FROM pg_class c
		 JOIN pg_namespace n ON n.oid=c.relnamespace
		 LEFT JOIN pg_index i ON i.indexrelid=c.oid
		 WHERE c.relname=$1 AND n.nspname=$2`, indexName, schema).Scan(&relkind, &valid, &existingDef)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// 目标 schema 中不存在同名对象，继续创建。
	case err != nil:
		return fmt.Errorf("检查索引 %s 状态失败: %w", indexName, err)
	case relkind != "i":
		return fmt.Errorf("目标 schema %s 中已存在同名对象 %s，但不是索引", schema, indexName)
	case !valid.Bool:
		if normalizeIndexDef(existingDef.String, schema) != expectedDef {
			return fmt.Errorf("索引 %s.%s 为无效索引且定义与迁移不一致，请核对后删除再重试", schema, indexName)
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("DROP INDEX CONCURRENTLY %s.%s", quoteIdent(schema), quoteIdent(indexName))); err != nil {
			return fmt.Errorf("删除无效索引 %s.%s 失败: %w", schema, indexName, err)
		}
	default:
		if normalizeIndexDef(existingDef.String, schema) != expectedDef {
			return fmt.Errorf("索引 %s.%s 已存在但定义与迁移不一致，请核对或删除后重试", schema, indexName)
		}
		// 已有同名且定义一致的索引：跳过创建，直接记录版本。
		if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, version); err != nil {
			return err
		}
		return nil
	}
	if _, err := conn.ExecContext(ctx, body); err != nil {
		return fmt.Errorf("迁移 %s 失败: %w", version, err)
	}
	// 创建后复核实际对象，避免同名非索引对象导致 IF NOT EXISTS 静默跳过。
	var createdValid bool
	var createdDef string
	if err := conn.QueryRowContext(ctx,
		`SELECT i.indisvalid, pg_get_indexdef(i.indexrelid)
		 FROM pg_index i
		 JOIN pg_class c ON c.oid=i.indexrelid
		 JOIN pg_namespace n ON n.oid=c.relnamespace
		 WHERE c.relname=$1 AND n.nspname=$2`, indexName, schema).Scan(&createdValid, &createdDef); err != nil {
		return fmt.Errorf("校验索引 %s.%s 失败: %w", schema, indexName, err)
	}
	if !createdValid {
		return fmt.Errorf("索引 %s.%s 创建后仍为无效状态", schema, indexName)
	}
	if normalizeIndexDef(createdDef, schema) != expectedDef {
		return fmt.Errorf("索引 %s.%s 创建后定义与迁移不一致", schema, indexName)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, version); err != nil {
		return err
	}
	return nil
}

// concurrentIndexTable 解析 CREATE INDEX ... ON 后的目标表引用，保留引号以便 to_regclass 解析。
func concurrentIndexTable(body string) (string, bool) {
	tokens := tokenizeSQL(stripSQLComments(body))
	for i := 0; i < len(tokens); i++ {
		if tokens[i].quoted || tokens[i].text != "on" {
			continue
		}
		j := i + 1
		if j < len(tokens) && !tokens[j].quoted && tokens[j].text == "only" {
			j++
		}
		if j >= len(tokens) {
			return "", false
		}
		table := tokens[j].text
		if j+2 < len(tokens) && !tokens[j+1].quoted && tokens[j+1].text == "." {
			table += "." + tokens[j+2].text
		}
		return table, true
	}
	return "", false
}

func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// stripSQLComments 去掉字符串字面量之外的注释，避免改写多行字符串内容。
func stripSQLComments(sqlText string) string {
	var b strings.Builder
	b.Grow(len(sqlText))
	for i := 0; i < len(sqlText); {
		c := sqlText[i]
		switch {
		case c == '\'' || c == '"':
			quote := c
			start := i
			i++
			for i < len(sqlText) {
				if sqlText[i] == quote {
					if i+1 < len(sqlText) && sqlText[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(sqlText[start:i])
		case c == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-':
			i += 2
			for i < len(sqlText) && sqlText[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*':
			depth := 1
			i += 2
			for i < len(sqlText) && depth > 0 {
				if sqlText[i] == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*' {
					depth++
					i += 2
				} else if sqlText[i] == '*' && i+1 < len(sqlText) && sqlText[i+1] == '/' {
					depth--
					i += 2
				} else {
					i++
				}
			}
			b.WriteByte(' ')
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

type sqlToken struct {
	text   string
	quoted bool
}

func tokenizeSQL(s string) []sqlToken {
	var tokens []sqlToken
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '\'' || c == '"':
			quote := c
			start := i
			i++
			for i < len(s) {
				if s[i] == quote {
					if i+1 < len(s) && s[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			tokens = append(tokens, sqlToken{text: s[start:i], quoted: true})
		case c == '(' || c == ')' || c == ',' || c == ';' || c == '.':
			tokens = append(tokens, sqlToken{text: string(c)})
			i++
		default:
			start := i
			for i < len(s) {
				c = s[i]
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '(' || c == ')' || c == ',' || c == ';' || c == '.' || c == '\'' || c == '"' {
					break
				}
				i++
			}
			tokens = append(tokens, sqlToken{text: strings.ToLower(s[start:i])})
		}
	}
	return tokens
}

// normalizeIndexDef 按 token 归一化索引定义：忽略关键字大小写、schema 前缀、
// CONCURRENTLY/IF NOT EXISTS/USING btree 与空白差异，但保留字符串字面量大小写和
// 谓词括号分组，避免把语义不同的索引判为相同。
func normalizeIndexDef(def, schema string) string {
	tokens := tokenizeSQL(stripSQLComments(def))
	out := make([]sqlToken, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if !t.quoted {
			if t.text == "concurrently" || t.text == ";" {
				continue
			}
			if t.text == "if" && i+2 < len(tokens) && !tokens[i+1].quoted && tokens[i+1].text == "not" && !tokens[i+2].quoted && tokens[i+2].text == "exists" {
				i += 2
				continue
			}
			if t.text == "using" && i+1 < len(tokens) && !tokens[i+1].quoted && tokens[i+1].text == "btree" {
				i++
				continue
			}
		}
		if schemaTokenMatches(t, schema) && i+2 < len(tokens) && !tokens[i+1].quoted && tokens[i+1].text == "." {
			i++
			continue
		}
		out = append(out, t)
	}
	for i := 0; i < len(out); i++ {
		if !out[i].quoted && out[i].text == "where" {
			out = stripOuterParens(out, i+1)
			break
		}
	}
	parts := make([]string, len(out))
	for i, t := range out {
		parts[i] = t.text
	}
	return strings.Join(parts, " ")
}

func schemaTokenMatches(t sqlToken, schema string) bool {
	if schema == "" {
		return false
	}
	if t.quoted {
		if len(t.text) >= 2 && t.text[0] == '"' && t.text[len(t.text)-1] == '"' {
			return strings.ReplaceAll(t.text[1:len(t.text)-1], `""`, `"`) == schema
		}
		return false
	}
	return t.text == strings.ToLower(schema)
}

func stripOuterParens(tokens []sqlToken, start int) []sqlToken {
	for start < len(tokens) && !tokens[start].quoted && tokens[start].text == "(" {
		depth := 0
		closing := -1
		for i := start; i < len(tokens); i++ {
			if tokens[i].quoted {
				continue
			}
			switch tokens[i].text {
			case "(":
				depth++
			case ")":
				depth--
				if depth == 0 {
					closing = i
				}
			}
			if closing >= 0 {
				break
			}
		}
		if closing != len(tokens)-1 {
			break
		}
		tokens = append(tokens[:start], tokens[start+1:closing]...)
	}
	return tokens
}
