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
	t.Cleanup(func() {
		_, _ = adminDB.Exec(`DROP SCHEMA IF EXISTS neat_sqldb_custom CASCADE`)
		_ = adminDB.Close()
	})

	sqlDB, err := sql.Open("postgres", baseDSN+`&search_path=neat_sqldb_custom`)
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
}
