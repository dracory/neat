//go:build integration

package postgres_test

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/dracory/neat"
	contractsschema "github.com/dracory/neat/contracts/database/schema"
	"github.com/dracory/neat/integration_tests/common"
)

// TestNewFromSQLDBDetectsSearchPathSchema proves schema metadata for a
// wrapped *sql.DB uses the connection's active PostgreSQL schema. Entitystore
// wraps host-owned handles this way; without detection, tables created in a
// non-public search_path schema are invisible to later index lookups.
func TestNewFromSQLDBDetectsSearchPathSchema(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	host := common.GetEnv("POSTGRES_HOST", "127.0.0.1")
	port := common.GetEnvInt("POSTGRES_PORT", 55432)
	database := common.GetEnv("POSTGRES_DATABASE", "test")
	username := common.GetEnv("POSTGRES_USER", "test")
	password := common.GetEnv("POSTGRES_PASS", "test")
	sslmode := common.GetEnv("POSTGRES_SSLMODE", "disable")
	baseDSN := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s",
		username, password, host, port, database, sslmode)

	adminDB, err := sql.Open("postgres", baseDSN)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	if _, err := adminDB.Exec(`CREATE SCHEMA IF NOT EXISTS neat_sqldb_custom`); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create custom schema: %v", err)
	}
	if _, err := adminDB.Exec(`
		CREATE SCHEMA IF NOT EXISTS neat_sqldb_outside;
		CREATE TABLE IF NOT EXISTS neat_sqldb_outside.neat_sqldb_hidden (
			id varchar(40) primary key
		);
	`); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create hidden schema table: %v", err)
	}
	if _, err := adminDB.Exec(`
		CREATE TABLE IF NOT EXISTS public.neat_sqldb_fallback_parent (
			id varchar(40) primary key
		);
		CREATE TABLE IF NOT EXISTS public.neat_sqldb_fallback_child (
			id varchar(40) primary key,
			parent_id varchar(40) references public.neat_sqldb_fallback_parent(id)
		);
		CREATE INDEX IF NOT EXISTS neat_sqldb_fallback_child_parent_idx
			ON public.neat_sqldb_fallback_child(parent_id);
		CREATE OR REPLACE VIEW public.neat_sqldb_view_only AS SELECT 1::integer AS id;
	`); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create public fallback tables: %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminDB.Exec(`DROP VIEW IF EXISTS public.neat_sqldb_view_only`)
		_, _ = adminDB.Exec(`DROP TABLE IF EXISTS public.neat_sqldb_fallback_child, public.neat_sqldb_fallback_parent`)
		_, _ = adminDB.Exec(`DROP SCHEMA IF EXISTS neat_sqldb_custom CASCADE`)
		_, _ = adminDB.Exec(`DROP SCHEMA IF EXISTS neat_sqldb_outside CASCADE`)
		_ = adminDB.Close()
	})

	sqlDB, err := sql.Open("postgres", baseDSN+`&search_path=neat_sqldb_custom,public`)
	if err != nil {
		t.Fatalf("open search_path connection: %v", err)
	}
	defer sqlDB.Close()

	db, err := neat.NewFromSQLDB(sqlDB)
	if err != nil {
		t.Fatalf("NewFromSQLDB: %v", err)
	}

	const tableName = "neat_sqldb_schema_probe"
	if err := db.Schema().Create(tableName, func(table contractsschema.Blueprint) {
		table.String("id", 40)
		table.Index("id")
	}); err != nil {
		t.Fatalf("create probe table: %v", err)
	}

	indexes, err := db.Schema().GetIndexes(tableName)
	if err != nil {
		t.Fatalf("GetIndexes: %v", err)
	}
	if len(indexes) == 0 {
		t.Fatal("GetIndexes returned no indexes for a table in the connection search_path schema")
	}

	const fallbackTable = "neat_sqldb_fallback_child"
	fallbackIndexes, err := db.Schema().GetIndexes(fallbackTable)
	if err != nil {
		t.Fatalf("GetIndexes for public fallback table: %v", err)
	}
	if len(fallbackIndexes) == 0 {
		t.Fatal("GetIndexes returned no indexes for a table resolved through the public search_path fallback")
	}

	fallbackColumns, err := db.Schema().GetColumns(fallbackTable)
	if err != nil {
		t.Fatalf("GetColumns for public fallback table: %v", err)
	}
	if len(fallbackColumns) == 0 {
		t.Fatal("GetColumns returned no columns for a table resolved through the public search_path fallback")
	}

	fallbackForeignKeys, err := db.Schema().GetForeignKeys(fallbackTable)
	if err != nil {
		t.Fatalf("GetForeignKeys for public fallback table: %v", err)
	}
	if len(fallbackForeignKeys) == 0 {
		t.Fatal("GetForeignKeys returned no keys for a table resolved through the public search_path fallback")
	}

	if !db.Schema().HasTable(tableName) {
		t.Fatal("HasTable did not find the table in the connection search_path schema")
	}
	if !db.Schema().HasTable(fallbackTable) {
		t.Fatal("HasTable did not find the public table resolved through the search_path fallback")
	}
	if db.Schema().HasTable("neat_sqldb_hidden") {
		t.Fatal("HasTable resolved an unqualified table outside the connection search_path")
	}
	if db.Schema().HasTable("neat_sqldb_view_only") {
		t.Fatal("HasTable treated a PostgreSQL view as a table")
	}
	if !db.Schema().HasTable("neat_sqldb_outside.neat_sqldb_hidden") {
		t.Fatal("HasTable did not find an explicitly schema-qualified table")
	}
}
