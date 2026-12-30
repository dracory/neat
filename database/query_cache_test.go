package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/dracory/neat/database/cache"
	_ "modernc.org/sqlite"
)

func TestQueryCacheNamespacesDistinctSQLiteFiles(t *testing.T) {
	backend := cache.NewMemory()
	dir := t.TempDir()
	open := func(name string) *Database {
		t.Helper()
		db, err := NewFromDSN("sqlite://"+filepath.Join(dir, name), WithQueryCache(backend, time.Minute), SkipPing())
		if err != nil {
			t.Fatalf("NewFromDSN failed: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if _, err := db.Query().Exec("CREATE TABLE cache_namespace_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create table failed: %v", err)
		}
		return db
	}
	first := open("one.db")
	second := open("two.db")
	if _, err := first.Query().Exec("INSERT INTO cache_namespace_test VALUES (1, 'one')"); err != nil {
		t.Fatalf("insert one failed: %v", err)
	}
	if _, err := second.Query().Exec("INSERT INTO cache_namespace_test VALUES (1, 'two')"); err != nil {
		t.Fatalf("insert two failed: %v", err)
	}

	var one, two map[string]any
	if err := first.Query().Table("cache_namespace_test").Cache(time.Minute).First(&one); err != nil {
		t.Fatalf("first read failed: %v", err)
	}
	if err := second.Query().Table("cache_namespace_test").Cache(time.Minute).First(&two); err != nil {
		t.Fatalf("second read failed: %v", err)
	}
	if one["name"] != "one" || two["name"] != "two" {
		t.Fatalf("shared backend mixed database results: one=%v two=%v", one["name"], two["name"])
	}
}

func TestQueryCacheSameSQLiteFileSharesInvalidation(t *testing.T) {
	backend := cache.NewMemory()
	dbPath := filepath.Join(t.TempDir(), "shared.db")
	open := func() *Database {
		t.Helper()
		db, err := NewFromDSN("sqlite://"+dbPath, WithQueryCache(backend, time.Minute), SkipPing())
		if err != nil {
			t.Fatalf("NewFromDSN failed: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	first := open()
	if _, err := first.Query().Exec("CREATE TABLE cache_shared_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := first.Query().Exec("INSERT INTO cache_shared_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var cached map[string]any
	if err := first.Query().Table("cache_shared_test").Cache(time.Minute).First(&cached); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	second := open()
	if _, err := second.Query().Table("cache_shared_test").Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("update failed: %v", err)
	}

	var refreshed map[string]any
	if err := first.Query().Table("cache_shared_test").Cache(time.Minute).First(&refreshed); err != nil {
		t.Fatalf("refreshed read failed: %v", err)
	}
	if refreshed["name"] != "after" {
		t.Fatalf("same-database instance did not share table invalidation: %v", refreshed["name"])
	}
}

func TestQueryCacheWrappedHandlesAreIsolatedByDefault(t *testing.T) {
	backend := cache.NewMemory()
	open := func(value string) *Database {
		t.Helper()
		sqlDB, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			t.Fatalf("sql.Open failed: %v", err)
		}
		if _, err := sqlDB.Exec("CREATE TABLE cache_namespace_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create table failed: %v", err)
		}
		if _, err := sqlDB.Exec("INSERT INTO cache_namespace_test VALUES (1, ?)", value); err != nil {
			t.Fatalf("insert failed: %v", err)
		}
		db, err := NewFromSQLDB(sqlDB, WithQueryCache(backend, time.Minute), WithDriver("sqlite"))
		if err != nil {
			t.Fatalf("NewFromSQLDB failed: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	first := open("one")
	second := open("two")

	var one, two map[string]any
	if err := first.Query().Table("cache_namespace_test").Cache(time.Minute).First(&one); err != nil {
		t.Fatalf("first read failed: %v", err)
	}
	if err := second.Query().Table("cache_namespace_test").Cache(time.Minute).First(&two); err != nil {
		t.Fatalf("second read failed: %v", err)
	}
	if one["name"] != "one" || two["name"] != "two" {
		t.Fatalf("wrapped handles shared cache results: one=%v two=%v", one["name"], two["name"])
	}
}

func TestWithQueryCacheUsesConfiguredBackend(t *testing.T) {
	backend := cache.NewMemory()
	dbPath := filepath.Join(t.TempDir(), "cache.db")
	db, err := NewFromDSN("sqlite://"+dbPath, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("NewFromDSN failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.Query().Exec("CREATE TABLE cache_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := db.Query().Exec("INSERT INTO cache_test VALUES (1, 'one')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var row map[string]any
	if err := db.Query().Table("cache_test").Cache(time.Minute).First(&row); err != nil {
		t.Fatalf("cached First failed: %v", err)
	}
	if backend.Len() == 0 {
		t.Fatal("configured backend did not receive the cached query result")
	}
}
