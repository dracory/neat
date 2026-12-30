package query

import (
	"context"
	"testing"

	contractsdb "github.com/dracory/neat/contracts/database"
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
	if first.namespacedCacheKey("same") == second.namespacedCacheKey("same") {
		t.Fatal("different database roles share a lookup key")
	}
	if first.namespacedCacheTag("table:users") != second.namespacedCacheTag("table:users") {
		t.Fatal("different database roles do not share table invalidation")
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
