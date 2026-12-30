package query

import (
	"context"
	"errors"
	"testing"

	contractsdb "github.com/dracory/neat/contracts/database"
	"github.com/dracory/neat/database/cache"
	neatdb "github.com/dracory/neat/database/db"
)

func TestCacheIdentitySeparatesLookupFromInvalidation(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver:   contractsdb.DriverPostgres,
		Host:     "db.example.com",
		Port:     5432,
		Database: "app",
		Username: "alice",
		Password: "secret-one",
	}
	otherRole := base
	otherRole.Username = "bob"
	otherRole.Password = "secret-two"

	first := NewQuery(context.Background(), nil, nil, "", nil, nil)
	second := NewQuery(context.Background(), nil, nil, "", nil, nil)
	if !first.UseStableCacheNamespace(base, "") || !second.UseStableCacheNamespace(otherRole, "") {
		t.Fatal("postgres physical identity was not stable")
	}
	var dest int
	if first.generatedCacheKey("SELECT 1", nil, &dest) == second.generatedCacheKey("SELECT 1", nil, &dest) {
		t.Fatal("different database roles share a lookup key")
	}
	if first.namespacedCacheTag("table:users") != second.namespacedCacheTag("table:users") {
		t.Fatal("different database roles do not share table invalidation")
	}
}

func TestCustomCacheKeysInvalidateAcrossRolesWithoutSharingResults(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver:   contractsdb.DriverPostgres,
		Host:     "db.example.com",
		Port:     5432,
		Database: "app",
		Username: "alice",
	}
	otherRole := base
	otherRole.Username = "bob"

	first := NewQuery(context.Background(), nil, nil, "", nil, nil)
	second := NewQuery(context.Background(), nil, nil, "", nil, nil)
	first.UseStableCacheNamespace(base, "")
	second.UseStableCacheNamespace(otherRole, "")
	backend := cache.NewMemory()
	first.UseCacheBackend(backend)
	second.UseCacheBackend(backend)

	key := first.namespacedCustomCacheKey("user:1")
	if key != second.namespacedCustomCacheKey("user:1") {
		t.Fatal("custom cache keys do not share manual invalidation identity")
	}
	value := 7
	payload, err := encodeCachedQueryResult(&value, first.cacheLookupNamespace())
	if err != nil {
		t.Fatalf("encode failed: %v", err)
	}
	var decoded int
	if err := decodeCachedQueryResult(payload, &decoded, second.cacheLookupNamespace()); !errors.Is(err, errCacheLookupMismatch) {
		t.Fatalf("cross-role custom payload was accepted: %v", err)
	}
	if err := backend.Set(context.Background(), key, payload, 0, nil); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := second.CacheInvalidate("user:1"); err != nil {
		t.Fatalf("CacheInvalidate failed: %v", err)
	}
	if backend.Len() != 0 {
		t.Fatal("custom key was not invalidated across roles")
	}
}

func TestCacheLookupIdentityIncludesResultSettings(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver:   contractsdb.DriverMysql,
		Host:     "db.example.com",
		Port:     3306,
		Database: "app",
		Username: "app",
		Loc:      "UTC",
	}
	otherLocation := base
	otherLocation.Loc = "America/New_York"

	firstStorage, firstLookup := stableConnectionCacheIdentity(base, "")
	secondStorage, secondLookup := stableConnectionCacheIdentity(otherLocation, "")
	if firstStorage == "" || firstStorage != secondStorage {
		t.Fatal("mysql physical namespace should ignore result settings")
	}
	if firstLookup == secondLookup {
		t.Fatal("mysql lookup namespace ignores Loc")
	}
}

func TestNativeMySQLDSNSharesPhysicalIdentity(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver: contractsdb.DriverMysql,
		Dsn:    "alice:secret@tcp(db.example.com:3307)/app?charset=utf8mb4&loc=UTC",
	}
	otherRole := base
	otherRole.Dsn = "bob:other@tcp(db.example.com:3307)/app?charset=utf8mb4&loc=UTC"
	otherLocation := base
	otherLocation.Dsn = "alice:secret@tcp(db.example.com:3307)/app?charset=utf8mb4&loc=America%2FNew_York"
	otherDatabase := base
	otherDatabase.Dsn = "alice:secret@tcp(db.example.com:3307)/archive?charset=utf8mb4&loc=UTC"

	baseStorage, baseLookup := stableConnectionCacheIdentity(base, "")
	roleStorage, roleLookup := stableConnectionCacheIdentity(otherRole, "")
	locationStorage, locationLookup := stableConnectionCacheIdentity(otherLocation, "")
	databaseStorage, _ := stableConnectionCacheIdentity(otherDatabase, "")
	if baseStorage == "" {
		t.Fatal("native mysql DSN did not produce a physical identity")
	}
	if baseStorage != roleStorage || baseStorage != locationStorage {
		t.Fatal("native mysql physical identity includes credentials or result settings")
	}
	if baseLookup == roleLookup {
		t.Fatal("native mysql lookup identity ignores role credentials")
	}
	if baseLookup == locationLookup {
		t.Fatal("native mysql lookup identity ignores Loc")
	}
	if baseStorage == databaseStorage {
		t.Fatal("native mysql physical identity ignores database name")
	}
}

func TestSQLiteEffectiveDSNControlsCacheIdentity(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver:   contractsdb.DriverSqlite,
		Database: "metadata-only.db",
		Dsn:      "/data/current.db",
	}
	other := base
	other.Dsn = "/data/archive.db"

	firstStorage, _ := stableConnectionCacheIdentity(base, "")
	secondStorage, _ := stableConnectionCacheIdentity(other, "")
	if firstStorage == "" || firstStorage == secondStorage {
		t.Fatal("explicit sqlite DSNs did not control cache identity")
	}

	memory := base
	memory.Dsn = ":memory:"
	if storage, _ := stableConnectionCacheIdentity(memory, ""); storage != "" {
		t.Fatal("explicit in-memory sqlite DSN was treated as stable")
	}
}

func TestTursoCredentialRotationKeepsInvalidationIdentity(t *testing.T) {
	base := neatdb.ConnectionConfig{
		Driver:   contractsdb.DriverTurso,
		Database: "app.turso.io",
		Password: "token-one",
	}
	rotated := base
	rotated.Password = "token-two"

	firstStorage, firstLookup := stableConnectionCacheIdentity(base, "")
	secondStorage, secondLookup := stableConnectionCacheIdentity(rotated, "")
	if firstStorage == "" || firstStorage != secondStorage {
		t.Fatal("turso invalidation identity includes credentials")
	}
	if firstLookup == secondLookup {
		t.Fatal("turso lookup identity does not include credentials")
	}
}
