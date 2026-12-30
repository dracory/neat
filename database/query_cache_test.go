package database

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dracory/neat/database/cache"
)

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
