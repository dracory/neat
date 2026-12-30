package query_test

import (
	"testing"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/query"
)

type cacheTestUser struct {
	ID   int
	Name string
}

func setupCacheTest(t *testing.T, table string) *query.TestQuery {
	t.Helper()
	w := openSQLiteQuery(t)
	execSQL(t, w, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, w, "INSERT INTO "+table+" VALUES (1, 'before')")
	w.SetTable(table)
	return w
}

func TestQueryCacheReturnsCachedResultWithoutQuerying(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_hit")
	w.Q.EnableQueryLog()

	var first cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	if first.Name != "before" {
		t.Fatalf("unexpected first name %q", first.Name)
	}
	queriesBefore := len(w.Q.GetQueryLog())

	execSQL(t, w, "UPDATE test_query_cache_hit SET name = 'after' WHERE id = 1")
	var cached cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&cached); err != nil {
		t.Fatalf("cached First failed: %v", err)
	}
	if cached.Name != "before" {
		t.Fatalf("expected cached value %q, got %q", "before", cached.Name)
	}
	if got := len(w.Q.GetQueryLog()); got != queriesBefore {
		t.Fatalf("cache hit executed a database query: before=%d after=%d", queriesBefore, got)
	}
}

func TestQueryCacheExpires(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_expiry")

	var first cacheTestUser
	if err := w.Q.Cache(10*time.Millisecond).Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	execSQL(t, w, "UPDATE test_query_cache_expiry SET name = 'after' WHERE id = 1")
	time.Sleep(25 * time.Millisecond)

	var expired cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&expired); err != nil {
		t.Fatalf("First after expiry failed: %v", err)
	}
	if expired.Name != "after" {
		t.Fatalf("expected refreshed value after expiry, got %q", expired.Name)
	}
}

func TestQueryCacheCustomKeyInvalidate(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_custom_key")

	var first cacheTestUser
	if err := w.Q.Cache("user:1", time.Minute).Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	execSQL(t, w, "UPDATE test_query_cache_custom_key SET name = 'after' WHERE id = 1")
	if err := w.Q.CacheInvalidate("user:1"); err != nil {
		t.Fatalf("CacheInvalidate failed: %v", err)
	}

	var refreshed cacheTestUser
	if err := w.Q.Cache("user:1", time.Minute).Where("id = ?", 1).First(&refreshed); err != nil {
		t.Fatalf("refreshed First failed: %v", err)
	}
	if refreshed.Name != "after" {
		t.Fatalf("expected invalidated value to refresh, got %q", refreshed.Name)
	}
}

func TestQueryCacheWriteInvalidatesTableEntries(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_write_invalidation")

	var first cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	if _, err := w.Q.Where("id = ?", 1).Update(map[string]any{"name": "after"}); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	var refreshed cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&refreshed); err != nil {
		t.Fatalf("refreshed First failed: %v", err)
	}
	if refreshed.Name != "after" {
		t.Fatalf("expected write to invalidate cached table entry, got %q", refreshed.Name)
	}
}

func TestQueryCacheTagsInvalidateAsGroup(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_tags")

	var first cacheTestUser
	if err := w.Q.Cache(time.Minute).CacheTags("users").Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	execSQL(t, w, "UPDATE test_query_cache_tags SET name = 'after' WHERE id = 1")
	if err := w.Q.CacheInvalidateTags("users"); err != nil {
		t.Fatalf("CacheInvalidateTags failed: %v", err)
	}

	var refreshed cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&refreshed); err != nil {
		t.Fatalf("refreshed First failed: %v", err)
	}
	if refreshed.Name != "after" {
		t.Fatalf("expected tag invalidation to refresh entry, got %q", refreshed.Name)
	}
}

func TestQueryCacheInvalidatesAfterTransactionCommit(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_tx")

	var first cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&first); err != nil {
		t.Fatalf("First failed: %v", err)
	}
	if err := w.Q.Transaction(func(tx orm.Query) error {
		_, err := tx.Table("test_query_cache_tx").Where("id = ?", 1).Update(map[string]any{"name": "after"})
		return err
	}); err != nil {
		t.Fatalf("Transaction failed: %v", err)
	}

	var refreshed cacheTestUser
	if err := w.Q.Cache(time.Minute).Where("id = ?", 1).First(&refreshed); err != nil {
		t.Fatalf("refreshed First failed: %v", err)
	}
	if refreshed.Name != "after" {
		t.Fatalf("expected transaction commit to invalidate cache, got %q", refreshed.Name)
	}
}

func TestQueryCacheWriteToJoinedTableInvalidatesEntry(t *testing.T) {
	w := openSQLiteQuery(t)
	execSQL(t, w, "CREATE TABLE cache_join_users (id INTEGER PRIMARY KEY, name TEXT)")
	execSQL(t, w, "CREATE TABLE cache_join_profiles (id INTEGER PRIMARY KEY, user_id INTEGER, bio TEXT)")
	execSQL(t, w, "INSERT INTO cache_join_users VALUES (1, 'user')")
	execSQL(t, w, "INSERT INTO cache_join_profiles VALUES (1, 1, 'before')")

	read := func(dest *map[string]any) error {
		return w.Q.Table("cache_join_users").
			Select("cache_join_users.name, cache_join_profiles.bio").
			Join("cache_join_profiles ON cache_join_profiles.user_id = cache_join_users.id").
			Cache(time.Minute).
			First(dest)
	}

	var first map[string]any
	if err := read(&first); err != nil {
		t.Fatalf("joined First failed: %v", err)
	}
	if first["bio"] != "before" {
		t.Fatalf("unexpected first bio %v", first["bio"])
	}
	if _, err := w.Q.Table("cache_join_profiles").Where("id = ?", 1).Update(map[string]any{"bio": "after"}); err != nil {
		t.Fatalf("joined table update failed: %v", err)
	}

	var refreshed map[string]any
	if err := read(&refreshed); err != nil {
		t.Fatalf("refreshed joined First failed: %v", err)
	}
	if refreshed["bio"] != "after" {
		t.Fatalf("expected joined table write to invalidate cache, got %v", refreshed["bio"])
	}
}

func TestQueryCacheCountRoundTrip(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_count")
	w.Q.EnableQueryLog()

	var count int64
	if err := w.Q.Cache(time.Minute).Count(&count); err != nil {
		t.Fatalf("Count failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected count 1, got %d", count)
	}
	queriesBefore := len(w.Q.GetQueryLog())
	execSQL(t, w, "INSERT INTO test_query_cache_count VALUES (2, 'after')")

	var cached int64
	if err := w.Q.Cache(time.Minute).Count(&cached); err != nil {
		t.Fatalf("cached Count failed: %v", err)
	}
	if cached != 1 {
		t.Fatalf("expected cached count 1, got %d", cached)
	}
	if got := len(w.Q.GetQueryLog()); got != queriesBefore {
		t.Fatalf("cache hit executed a database query: before=%d after=%d", queriesBefore, got)
	}
}

func TestQueryCachePreservesNonNilEmptySlice(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_empty_slice")

	users := make([]cacheTestUser, 0)
	if err := w.Q.Cache(time.Minute).Where("id = ?", 99).Find(&users); err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	cached := make([]cacheTestUser, 0)
	if err := w.Q.Cache(time.Minute).Where("id = ?", 99).Find(&cached); err != nil {
		t.Fatalf("cached Find failed: %v", err)
	}
	if cached == nil {
		t.Fatal("cached empty slice became nil")
	}
}

func TestQueryCacheFindRoundTrip(t *testing.T) {
	w := setupCacheTest(t, "test_query_cache_find")
	execSQL(t, w, "INSERT INTO test_query_cache_find VALUES (2, 'second')")

	var users []cacheTestUser
	if err := w.Q.Cache(time.Minute).OrderBy("id").Find(&users); err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	execSQL(t, w, "UPDATE test_query_cache_find SET name = 'changed' WHERE id = 1")

	var cached []cacheTestUser
	if err := w.Q.Cache(time.Minute).OrderBy("id").Find(&cached); err != nil {
		t.Fatalf("cached Find failed: %v", err)
	}
	if len(cached) != 2 || cached[0].Name != "before" || cached[1].Name != "second" {
		t.Fatalf("unexpected cached users: %#v", cached)
	}
}
