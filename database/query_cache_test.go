package database

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/dracory/neat/database/cache"
	neatdb "github.com/dracory/neat/database/db"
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

func TestQueryCacheSharedMemoryHandlesAlwaysReadCurrentRows(t *testing.T) {
	backend := cache.NewMemory()
	dsn := "file:neat-cache-shared-test?mode=memory&cache=shared"
	cfg := neatdb.DBConfig{
		Default: "first",
		Connections: map[string]neatdb.ConnectionConfig{
			"first":  {Driver: "sqlite", Dsn: dsn},
			"second": {Driver: "sqlite", Dsn: dsn},
		},
	}
	first, err := New(cfg, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = first.Close() })
	second, err := first.Connection("second")
	if err != nil {
		t.Fatalf("Connection failed: %v", err)
	}

	if _, err := first.Query().Exec("CREATE TABLE cache_shared_memory_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := first.Query().Exec("INSERT INTO cache_shared_memory_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var cached map[string]any
	if err := first.Query().Table("cache_shared_memory_test").Cache(time.Minute).First(&cached); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	if _, err := second.Query().Table("cache_shared_memory_test").Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("second handle update failed: %v", err)
	}

	var refreshed map[string]any
	if err := first.Query().Table("cache_shared_memory_test").Cache(time.Minute).First(&refreshed); err != nil {
		t.Fatalf("refreshed read failed: %v", err)
	}
	if refreshed["name"] != "after" {
		t.Fatalf("shared memory cache served stale row: %v", refreshed["name"])
	}
}

func TestQueryCacheSharedMemoryExplicitNamespaceSharesInvalidation(t *testing.T) {
	backend := cache.NewMemory()
	dsn := "file:neat-cache-shared-explicit-test?mode=memory&cache=shared"
	open := func() *Database {
		t.Helper()
		cfg := neatdb.DBConfig{
			Default: "default",
			Connections: map[string]neatdb.ConnectionConfig{
				"default": {Driver: "sqlite", Dsn: dsn},
			},
		}
		db, err := New(cfg, WithQueryCache(backend, time.Minute), WithQueryCacheNamespace("shared-memory-test"), SkipPing())
		if err != nil {
			t.Fatalf("New failed: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	first := open()
	second := open()

	if _, err := first.Query().Exec("CREATE TABLE cache_shared_memory_explicit_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := first.Query().Exec("INSERT INTO cache_shared_memory_explicit_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var cached map[string]any
	if err := first.Query().Table("cache_shared_memory_explicit_test").Cache(time.Minute).First(&cached); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	if _, err := second.Query().Table("cache_shared_memory_explicit_test").Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("second handle update failed: %v", err)
	}

	var refreshed map[string]any
	if err := first.Query().Table("cache_shared_memory_explicit_test").Cache(time.Minute).First(&refreshed); err != nil {
		t.Fatalf("refreshed read failed: %v", err)
	}
	if refreshed["name"] != "after" {
		t.Fatalf("explicit shared-memory namespace did not invalidate cached row: %v", refreshed["name"])
	}
}

func TestQueryCacheSharedMemorySQLDBHandleSharesInvalidation(t *testing.T) {
	backend := cache.NewMemory()
	dsn := "file:neat-wrapped-shared-memory-test?mode=memory&cache=shared"
	cfg := neatdb.DBConfig{
		Default: "default",
		Connections: map[string]neatdb.ConnectionConfig{
			"default": {Driver: "sqlite", Dsn: dsn},
		},
	}
	configured, err := New(cfg, WithQueryCache(backend, time.Minute), WithQueryCacheNamespace("wrapped-shared-memory"), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = configured.Close() })

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("sql.Open failed: %v", err)
	}
	wrapped, err := NewFromSQLDB(sqlDB,
		WithDriver("sqlite"),
		WithQueryCache(backend, time.Minute),
		WithQueryCacheNamespace("wrapped-shared-memory"),
		WithQueryCacheDSN(dsn),
		SkipPing(),
	)
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("NewFromSQLDB failed: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if got := wrapped.config.Connections["default"].Dsn; got != "" {
		t.Fatalf("cache identity DSN leaked into wrapped connection config: %q", got)
	}

	if _, err := configured.Query().Exec("CREATE TABLE cache_wrapped_memory_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := configured.Query().Exec("INSERT INTO cache_wrapped_memory_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var cached map[string]any
	if err := configured.Query().Table("cache_wrapped_memory_test").Cache(time.Minute).First(&cached); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	if _, err := wrapped.Query().Table("cache_wrapped_memory_test").Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("wrapped update failed: %v", err)
	}

	var refreshed map[string]any
	if err := configured.Query().Table("cache_wrapped_memory_test").Cache(time.Minute).First(&refreshed); err != nil {
		t.Fatalf("refreshed read failed: %v", err)
	}
	if refreshed["name"] != "after" {
		t.Fatalf("wrapped shared-memory handle did not invalidate cached row: %v", refreshed["name"])
	}
}

func TestQueryCacheQueryLevelConnectionUsesConfiguredNamespace(t *testing.T) {
	backend := cache.NewMemory()
	cfg := neatdb.DBConfig{
		Default: "main",
		Connections: map[string]neatdb.ConnectionConfig{
			"main":   {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "main.db")},
			"memory": {Driver: "sqlite", Dsn: "file:neat-query-level-shared-test?mode=memory&cache=shared"},
		},
	}
	db, err := New(cfg, WithQueryCache(backend, time.Minute), WithQueryCacheNamespace("query-level-shared-memory"), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	memoryQuery := db.Query().Connection("memory")
	if _, err := memoryQuery.Exec("CREATE TABLE cache_query_level_memory_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := memoryQuery.Exec("INSERT INTO cache_query_level_memory_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var row map[string]any
	if err := db.Query().Connection("memory").Table("cache_query_level_memory_test").Cache(time.Minute).First(&row); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	if backend.Len() == 0 {
		t.Fatal("query-level shared-memory connection did not populate the configured cache")
	}
}

func TestQueryCacheQueryLevelSharedMemoryDatabasesRemainIsolated(t *testing.T) {
	backend := cache.NewMemory()
	cfg := neatdb.DBConfig{
		Default: "main",
		Connections: map[string]neatdb.ConnectionConfig{
			"main":    {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "main.db")},
			"live":    {Driver: "sqlite", Dsn: "file:neat-query-level-live?mode=memory&cache=shared"},
			"archive": {Driver: "sqlite", Dsn: "file:neat-query-level-archive?mode=memory&cache=shared"},
		},
	}
	db, err := New(cfg, WithQueryCache(backend, time.Minute), WithQueryCacheNamespace("query-level-shared-memory"), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	for _, item := range []struct {
		connection string
		value      string
	}{{"live", "live"}, {"archive", "archive"}} {
		q := db.Query().Connection(item.connection)
		if _, err := q.Exec("CREATE TABLE cache_distinct_memory_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create %s table failed: %v", item.connection, err)
		}
		if _, err := q.Exec("INSERT INTO cache_distinct_memory_test VALUES (1, ?)", item.value); err != nil {
			t.Fatalf("insert %s failed: %v", item.connection, err)
		}
	}

	var liveRow, archiveRow map[string]any
	if err := db.Query().Connection("live").Table("cache_distinct_memory_test").Cache(time.Minute).First(&liveRow); err != nil {
		t.Fatalf("live read failed: %v", err)
	}
	if err := db.Query().Connection("archive").Table("cache_distinct_memory_test").Cache(time.Minute).First(&archiveRow); err != nil {
		t.Fatalf("archive read failed: %v", err)
	}
	if liveRow["name"] != "live" || archiveRow["name"] != "archive" {
		t.Fatalf("shared-memory cache mixed databases: live=%v archive=%v", liveRow["name"], archiveRow["name"])
	}
}

func TestQueryCacheNamespaceOverrideDoesNotMergeNamedConnections(t *testing.T) {
	backend := cache.NewMemory()
	dir := t.TempDir()
	cfg := neatdb.DBConfig{
		Default: "main",
		Connections: map[string]neatdb.ConnectionConfig{
			"main":    {Driver: "sqlite", Database: filepath.Join(dir, "main.db")},
			"archive": {Driver: "sqlite", Database: filepath.Join(dir, "archive.db")},
		},
	}
	db, err := New(cfg, WithQueryCache(backend, time.Minute), WithQueryCacheNamespace("shared"), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	archive, err := db.Connection("archive")
	if err != nil {
		t.Fatalf("Connection failed: %v", err)
	}

	for _, item := range []struct {
		database *Database
		value    string
	}{{db, "main"}, {archive, "archive"}} {
		if _, err := item.database.Query().Exec("CREATE TABLE cache_named_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create table failed: %v", err)
		}
		if _, err := item.database.Query().Exec("INSERT INTO cache_named_test VALUES (1, ?)", item.value); err != nil {
			t.Fatalf("insert failed: %v", err)
		}
	}

	var mainRow, archiveRow map[string]any
	if err := db.Query().Table("cache_named_test").Cache(time.Minute).First(&mainRow); err != nil {
		t.Fatalf("main read failed: %v", err)
	}
	if err := archive.Query().Table("cache_named_test").Cache(time.Minute).First(&archiveRow); err != nil {
		t.Fatalf("archive read failed: %v", err)
	}
	if mainRow["name"] != "main" || archiveRow["name"] != "archive" {
		t.Fatalf("namespace override merged named databases: main=%v archive=%v", mainRow["name"], archiveRow["name"])
	}
}

func TestQueryCacheExplicitSQLiteDSNsRemainIsolated(t *testing.T) {
	backend := cache.NewMemory()
	dir := t.TempDir()
	cfg := neatdb.DBConfig{
		Default: "current",
		Connections: map[string]neatdb.ConnectionConfig{
			"current": {Driver: "sqlite", Database: "metadata.db", Dsn: filepath.Join(dir, "current.db")},
			"archive": {Driver: "sqlite", Database: "metadata.db", Dsn: filepath.Join(dir, "archive.db")},
		},
	}
	db, err := New(cfg, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	archive, err := db.Connection("archive")
	if err != nil {
		t.Fatalf("Connection failed: %v", err)
	}

	for _, item := range []struct {
		database *Database
		value    string
	}{{db, "current"}, {archive, "archive"}} {
		if _, err := item.database.Query().Exec("CREATE TABLE cache_dsn_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create table failed: %v", err)
		}
		if _, err := item.database.Query().Exec("INSERT INTO cache_dsn_test VALUES (1, ?)", item.value); err != nil {
			t.Fatalf("insert failed: %v", err)
		}
	}

	var currentRow, archiveRow map[string]any
	if err := db.Query().Table("cache_dsn_test").Cache(time.Minute).First(&currentRow); err != nil {
		t.Fatalf("current read failed: %v", err)
	}
	if err := archive.Query().Table("cache_dsn_test").Cache(time.Minute).First(&archiveRow); err != nil {
		t.Fatalf("archive read failed: %v", err)
	}
	if currentRow["name"] != "current" || archiveRow["name"] != "archive" {
		t.Fatalf("explicit DSNs shared cache results: current=%v archive=%v", currentRow["name"], archiveRow["name"])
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

func TestQueryCacheSQLiteUppercaseOptionsStillShareFileIdentity(t *testing.T) {
	backend := cache.NewMemory()
	dbPath := filepath.Join(t.TempDir(), "uppercase-options.db")
	reader, err := NewFromDSN("sqlite://"+dbPath, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("NewFromDSN failed: %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	writerCfg := neatdb.DBConfig{
		Default: "writer",
		Connections: map[string]neatdb.ConnectionConfig{
			"writer": {Driver: "sqlite", Dsn: "file:" + dbPath + "?MODE=memory&CACHE=shared"},
		},
	}
	writer, err := New(writerCfg, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("writer New failed: %v", err)
	}
	t.Cleanup(func() { _ = writer.Close() })

	if _, err := reader.Query().Exec("CREATE TABLE cache_uppercase_options_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatalf("create table failed: %v", err)
	}
	if _, err := reader.Query().Exec("INSERT INTO cache_uppercase_options_test VALUES (1, 'before')"); err != nil {
		t.Fatalf("insert failed: %v", err)
	}

	var cached map[string]any
	if err := reader.Query().Table("cache_uppercase_options_test").Cache(time.Minute).First(&cached); err != nil {
		t.Fatalf("cached read failed: %v", err)
	}
	if _, err := writer.Query().Table("cache_uppercase_options_test").Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("uppercase URI update failed: %v", err)
	}

	var refreshed map[string]any
	if err := reader.Query().Table("cache_uppercase_options_test").Cache(time.Minute).First(&refreshed); err != nil {
		t.Fatalf("refreshed read failed: %v", err)
	}
	if refreshed["name"] != "after" {
		t.Fatalf("uppercase URI write did not invalidate file cache: %v", refreshed["name"])
	}
}

func TestQueryCacheBypassesRoutedReplicas(t *testing.T) {
	backend := cache.NewMemory()
	dir := t.TempDir()
	writePath := filepath.Join(dir, "primary.db")
	readPath := filepath.Join(dir, "replica.db")
	for _, item := range []struct {
		path  string
		value string
	}{{writePath, "primary"}, {readPath, "replica"}} {
		sqlDB, err := sql.Open("sqlite", item.path)
		if err != nil {
			t.Fatalf("sql.Open failed: %v", err)
		}
		if _, err := sqlDB.Exec("CREATE TABLE cache_replica_test (id INTEGER PRIMARY KEY, name TEXT)"); err != nil {
			t.Fatalf("create table failed: %v", err)
		}
		if _, err := sqlDB.Exec("INSERT INTO cache_replica_test VALUES (1, ?)", item.value); err != nil {
			t.Fatalf("insert failed: %v", err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	}

	cfg := neatdb.DBConfig{
		Default: "main",
		Connections: map[string]neatdb.ConnectionConfig{
			"main": {
				Driver:   "sqlite",
				Database: writePath,
				Read:     []neatdb.ReplicaConfig{{Database: readPath}},
			},
		},
	}
	db, err := New(cfg, WithQueryCache(backend, time.Minute), SkipPing())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var row map[string]any
	if err := db.Query().Table("cache_replica_test").Cache(time.Minute).First(&row); err != nil {
		t.Fatalf("replica read failed: %v", err)
	}
	if row["name"] != "replica" {
		t.Fatalf("read did not use configured replica: %v", row["name"])
	}
	if backend.Len() != 0 {
		t.Fatal("routed replica read was cached")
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
