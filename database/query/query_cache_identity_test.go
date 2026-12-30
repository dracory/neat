package query

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	contractsdb "github.com/dracory/neat/contracts/database"
	"github.com/dracory/neat/database/cache"
	neatdb "github.com/dracory/neat/database/db"
	_ "github.com/lib/pq"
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
	otherSettings := base
	otherSettings.Dsn = "alice:secret@tcp(db.example.com:3307)/app?charset=utf8mb4&loc=UTC&parseTime=false"

	baseStorage, baseLookup := stableConnectionCacheIdentity(base, "")
	roleStorage, roleLookup := stableConnectionCacheIdentity(otherRole, "")
	locationStorage, locationLookup := stableConnectionCacheIdentity(otherLocation, "")
	databaseStorage, _ := stableConnectionCacheIdentity(otherDatabase, "")
	settingsStorage, settingsLookup := stableConnectionCacheIdentity(otherSettings, "")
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
	if baseStorage != settingsStorage {
		t.Fatal("native mysql physical identity includes driver settings")
	}
	if baseLookup == settingsLookup {
		t.Fatal("native mysql lookup identity ignores driver settings")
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

func TestSQLiteAliasesSharePhysicalIdentity(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "cache.db")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatalf("create sqlite file: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close sqlite file: %v", err)
	}

	direct := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Database: filename}
	uri := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Dsn: "file://" + filename + "?cache=shared"}
	directStorage, _ := stableConnectionCacheIdentity(direct, filename)
	uriStorage, uriLookup := stableConnectionCacheIdentity(uri, uri.Dsn)
	if directStorage == "" || directStorage != uriStorage {
		t.Fatalf("sqlite aliases have different storage identities: %q vs %q", directStorage, uriStorage)
	}
	if uriLookup != "cache=shared" {
		t.Fatalf("sqlite URI options missing from lookup identity: %q", uriLookup)
	}
}

func TestUnixSocketCacheIdentityIsCaseSensitive(t *testing.T) {
	base := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@unix(/tmp/MySQL.sock)/app"}
	other := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@unix(/tmp/mysql.sock)/app"}

	firstStorage, _ := stableConnectionCacheIdentity(base, "")
	secondStorage, _ := stableConnectionCacheIdentity(other, "")
	if firstStorage == "" || firstStorage == secondStorage {
		t.Fatal("unix socket paths were lowercased in physical cache identity")
	}
}

func TestTursoEndpointPreservesPort(t *testing.T) {
	first := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Database: "localhost:8080?tls=0"}
	second := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Database: "localhost:8081?tls=0"}

	firstStorage, _ := stableConnectionCacheIdentity(first, "libsql://localhost:8080?tls=0")
	secondStorage, _ := stableConnectionCacheIdentity(second, "libsql://localhost:8081?tls=0")
	if firstStorage == "" || firstStorage == secondStorage {
		t.Fatal("turso endpoint ports were merged in physical cache identity")
	}
}

func TestNativeMySQLDefaultLoopbackIdentity(t *testing.T) {
	implicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@/app"}
	explicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@tcp(127.0.0.1:3306)/app"}

	implicitStorage, _ := stableConnectionCacheIdentity(implicit, "")
	explicitStorage, _ := stableConnectionCacheIdentity(explicit, "")
	if implicitStorage == "" || implicitStorage != explicitStorage {
		t.Fatal("native mysql default loopback did not match explicit 127.0.0.1:3306")
	}
}

func TestSQLitePercentEscapesUseDriverSemantics(t *testing.T) {
	dir := t.TempDir()
	plainEscaped := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Database: filepath.Join(dir, "orders%20archive.db")}
	plainSpace := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Database: filepath.Join(dir, "orders archive.db")}
	uriSpace := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Dsn: "file://" + filepath.Join(dir, "orders%20archive.db")}
	uriDoubleEscaped := neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Dsn: "file://" + filepath.Join(dir, "orders%2520archive.db")}

	plainEscapedStorage, _ := stableConnectionCacheIdentity(plainEscaped, plainEscaped.Database)
	plainSpaceStorage, _ := stableConnectionCacheIdentity(plainSpace, plainSpace.Database)
	uriSpaceStorage, _ := stableConnectionCacheIdentity(uriSpace, uriSpace.Dsn)
	uriDoubleEscapedStorage, _ := stableConnectionCacheIdentity(uriDoubleEscaped, uriDoubleEscaped.Dsn)
	if plainEscapedStorage == plainSpaceStorage {
		t.Fatal("plain sqlite filenames were percent-decoded")
	}
	if uriSpaceStorage != plainSpaceStorage {
		t.Fatal("sqlite file URI was not decoded exactly once")
	}
	if uriDoubleEscapedStorage == uriSpaceStorage {
		t.Fatal("sqlite file URI was percent-decoded twice")
	}
}

func TestTursoDefaultTLSPortSharesPhysicalIdentity(t *testing.T) {
	implicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "libsql://db.example.com"}
	explicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "libsql://db.example.com:443"}

	implicitStorage, _ := stableConnectionCacheIdentity(implicit, implicit.Dsn)
	explicitStorage, _ := stableConnectionCacheIdentity(explicit, explicit.Dsn)
	if implicitStorage == "" || implicitStorage != explicitStorage {
		t.Fatal("turso default TLS port did not match explicit port 443")
	}
}

func TestNativeMySQLEmptyTCPAddressUsesDefaultLoopback(t *testing.T) {
	emptyTCP := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@tcp()/app"}
	explicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@tcp(127.0.0.1:3306)/app"}

	emptyTCPStorage, _ := stableConnectionCacheIdentity(emptyTCP, "")
	explicitStorage, _ := stableConnectionCacheIdentity(explicit, "")
	if emptyTCPStorage == "" || emptyTCPStorage != explicitStorage {
		t.Fatal("native mysql tcp() did not use the default loopback address")
	}
}

func TestTursoTransportSchemesRemainDistinct(t *testing.T) {
	tls := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "libsql://db.example.com"}
	plain := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "libsql://db.example.com:443?tls=0"}

	tlsStorage, _ := stableConnectionCacheIdentity(tls, tls.Dsn)
	plainStorage, _ := stableConnectionCacheIdentity(plain, plain.Dsn)
	if tlsStorage == "" || tlsStorage == plainStorage {
		t.Fatal("turso transport schemes were merged in physical cache identity")
	}
}

func TestTursoLocalFileAliasesSharePhysicalIdentity(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "cache.db")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatalf("create sqlite file: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close sqlite file: %v", err)
	}

	plain := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "file:" + filename}
	uri := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "file://" + filename}
	plainStorage, _ := stableConnectionCacheIdentity(plain, plain.Dsn)
	uriStorage, _ := stableConnectionCacheIdentity(uri, uri.Dsn)
	if plainStorage == "" || plainStorage != uriStorage {
		t.Fatal("turso local file aliases have different physical identities")
	}
}

func TestNativeMySQLIPv6DefaultPortSharesPhysicalIdentity(t *testing.T) {
	implicitPort := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@tcp([::1])/app"}
	explicitPort := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@tcp([::1]:3306)/app"}

	implicitStorage, _ := stableConnectionCacheIdentity(implicitPort, "")
	explicitStorage, _ := stableConnectionCacheIdentity(explicitPort, "")
	if implicitStorage == "" || implicitStorage != explicitStorage {
		t.Fatal("native mysql IPv6 default port did not match explicit port 3306")
	}
}

func TestNativeMySQLNetworkAliasesSharePhysicalIdentity(t *testing.T) {
	forms := []string{
		"alice:secret@/app",
		"alice:secret@tcp/app",
		"alice:secret@tcp()/app",
		"alice:secret@tcp(127.0.0.1:3306)/app",
	}
	var first string
	for _, dsn := range forms {
		storage, _ := stableConnectionCacheIdentity(neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: dsn}, "")
		if storage == "" {
			t.Fatalf("native mysql DSN %q did not produce a physical identity", dsn)
		}
		if first == "" {
			first = storage
		} else if storage != first {
			t.Fatalf("native mysql DSN %q did not share default identity", dsn)
		}
	}
}

func TestNativeMySQLDefaultUnixSocketSharesPhysicalIdentity(t *testing.T) {
	implicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@unix/app"}
	explicit := neatdb.ConnectionConfig{Driver: contractsdb.DriverMysql, Dsn: "alice:secret@unix(/tmp/mysql.sock)/app"}

	implicitStorage, _ := stableConnectionCacheIdentity(implicit, "")
	explicitStorage, _ := stableConnectionCacheIdentity(explicit, "")
	if implicitStorage == "" || implicitStorage != explicitStorage {
		t.Fatal("native mysql default unix socket did not match /tmp/mysql.sock")
	}
}

func TestTursoPrivateMemoryUsesInstanceIdentity(t *testing.T) {
	first := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "file:/tmp/orders.db?mode=memory&cache=private"}
	second := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "file:///tmp/orders.db?mode=memory&cache=private"}

	if storage, _ := stableConnectionCacheIdentity(first, first.Dsn); storage != "" {
		t.Fatal("private turso memory database produced a stable physical identity")
	}
	if storage, _ := stableConnectionCacheIdentity(second, second.Dsn); storage != "" {
		t.Fatal("private turso memory database alias produced a stable physical identity")
	}
}

func TestTursoTransportAliasesSharePhysicalIdentity(t *testing.T) {
	httpConn := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "libsql://localhost:8080?tls=0"}
	wsConn := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "ws://localhost:8080"}
	httpsConn := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "https://db.example.com"}
	wssConn := neatdb.ConnectionConfig{Driver: contractsdb.DriverTurso, Dsn: "wss://db.example.com"}

	httpStorage, _ := stableConnectionCacheIdentity(httpConn, httpConn.Dsn)
	wsStorage, _ := stableConnectionCacheIdentity(wsConn, wsConn.Dsn)
	httpsStorage, _ := stableConnectionCacheIdentity(httpsConn, httpsConn.Dsn)
	wssStorage, _ := stableConnectionCacheIdentity(wssConn, wssConn.Dsn)
	if httpStorage == "" || httpStorage != wsStorage {
		t.Fatal("plain turso HTTP and WebSocket transports did not share identity")
	}
	if httpsStorage == "" || httpsStorage != wssStorage {
		t.Fatal("TLS turso HTTP and WebSocket transports did not share identity")
	}
	if httpStorage == httpsStorage {
		t.Fatal("plain and TLS turso transports share identity")
	}
}

func TestSQLiteSharedMemoryIdentityDetection(t *testing.T) {
	shared := []string{
		"file:orders?mode=memory&cache=shared",
		"file::memory:?cache=shared",
		"file:%3Amemory%3A?cache=shared",
	}
	for _, identity := range shared {
		if !sqliteSharedMemoryCacheIdentity(identity) {
			t.Fatalf("shared memory identity %q was not detected", identity)
		}
	}

	private := []string{
		":memory:",
		"file:orders?MODE=memory&CACHE=shared",
		"file:orders?mode=memory",
		"file:orders?cache=shared",
		"file:orders?mode=memory&cache=private",
	}
	for _, identity := range private {
		if sqliteSharedMemoryCacheIdentity(identity) {
			t.Fatalf("private identity %q was detected as shared memory", identity)
		}
	}
}

func TestSharedMemoryNamespaceScopesDatabaseName(t *testing.T) {
	conn := func(dsn string) neatdb.ConnectionConfig {
		return neatdb.ConnectionConfig{Driver: contractsdb.DriverSqlite, Dsn: dsn}
	}
	first := scopedSharedMemoryCacheNamespace("base", conn("file:orders?mode=memory&cache=shared"), "")
	alias := scopedSharedMemoryCacheNamespace("base", conn("file:orders?cache=shared&mode=memory"), "")
	encodedAlias := scopedSharedMemoryCacheNamespace("base", conn("file:order%73?mode=memory&cache=shared"), "")
	different := scopedSharedMemoryCacheNamespace("base", conn("file:archive?mode=memory&cache=shared"), "")
	slashDistinct := scopedSharedMemoryCacheNamespace("base", conn("file:/orders?mode=memory&cache=shared"), "")

	if first == "" || first != alias || first != encodedAlias {
		t.Fatal("equivalent shared-memory URIs did not share a scoped namespace")
	}
	if first == different || first == slashDistinct {
		t.Fatal("distinct shared-memory URIs share a scoped namespace")
	}
}

func TestQueryConnectionRetainsConfiguredNamespaceForOpaqueDSN(t *testing.T) {
	dsn := "host=localhost dbname=app user=app sslmode=disable"
	cfg := &neatdb.DBConfig{
		Connections: map[string]neatdb.ConnectionConfig{
			"main":  {Driver: contractsdb.DriverPostgres, Dsn: dsn},
			"alias": {Driver: contractsdb.DriverPostgres, Dsn: dsn},
		},
	}
	root := NewQuery(context.Background(), nil, nil, "main", cfg, nil)
	root.UseConfiguredCacheNamespace("app")

	connected, ok := root.Connection("alias").(*Query)
	if !ok {
		t.Fatal("query-level connection did not return a query")
	}
	if sqlDB, err := connected.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if connected.CacheNamespaceOverride() != "app" {
		t.Fatalf("opaque named connection lost configured namespace %q", connected.CacheNamespaceOverride())
	}
}
