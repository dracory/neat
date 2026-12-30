# Query Caching

**Date**: June 1, 2026
**Last Reviewed**: December 30, 2026
**Status**: Completed
**Priority**: Medium
**Impact**: Medium
**Effort**: Medium
**ROI**: Medium

## Description

Add query result caching with TTL support.

## Implemented

- `Cache(ttl)` caches the next terminal read using a generated key derived from the SQL, bindings, destination type, and physical/logical database namespace.
- `Cache(key, ttl)` uses a caller-supplied key. `Cache()` and `Cache(key)` use the configured default TTL (five minutes unless overridden).
- `CacheInvalidate(keys...)` removes custom-keyed entries.
- `CacheTags(tags...)` attaches caller-defined tags, and `CacheInvalidateTags(tags...)` performs bulk invalidation.
- The primary table and simple joined tables are automatically tagged on every cached read. Successful `Create`, `InsertGetId`, `Save`, `Update`, `Delete`, `SoftDelete`, `HardDelete`, and soft-delete restore operations invalidate entries for the written table.
- Transactional writes defer cache invalidation until commit; rollback leaves existing entries intact.
- Cached terminal reads include `First`, `Find`, `Get`, `Scan`, `Count`, `Exists`, `Sum`, `Avg`, `Min`, `Max`, `Value`, and `Pluck`.
- `database/cache.Backend` is the pluggable backend interface, including generation-checked conditional publication. `database/cache.Memory` is the built-in bounded in-memory backend and the default when caching is requested. `database/cache.Redis` is the built-in shared Redis backend with expiry-aware tag indexes.
- `database.WithQueryCache(backend, defaultTTL)` configures a shared backend and default TTL for a database instance. `database.WithQueryCacheNamespace(namespace)` supplies the shared logical namespace for handles whose physical identity cannot be inferred. `database.WithQueryCacheDSN(dsn)` supplies the original DSN for a wrapped `*sql.DB` so physical cache identity can be derived without opening another connection.
- Configured connections derive invalidation identity from their driver and physical database endpoint without authentication. An explicit DSN takes precedence over individual metadata fields because it is the input actually opened by the driver; supported native MySQL `user:pass@tcp(host:port)/db` DSNs are parsed for endpoint, database, credentials, charset, and location. Lookup keys additionally include credentials and result-affecting settings such as database role and time-zone/location settings, preventing cross-role or cross-representation reuse while preserving shared write invalidation across credential rotation. Named connections always derive independent physical identities when available rather than inheriting the default connection namespace. `NewFromSQLDB` handles are isolated by default because their physical identity cannot be inspected reliably unless the original DSN is supplied explicitly.
- Connections configured with read/write replica routing bypass cached reads because replication relationships cannot be verified automatically. SQLite and Turso named in-memory databases using `cache=shared` bypass cached reads unless an explicit shared namespace is configured, because their cross-handle lifetime cannot be tracked safely.
- Cache publications capture dependency generations before reading the database and publish only if those generations are unchanged, preventing an in-flight stale read from republishing after concurrent invalidation.
- Non-empty slices/maps, non-zero structs, and non-nil interface destinations bypass cache lookup and storage so caller-supplied state cannot become part of a cached payload.

## Usage

```go
// Cache query for 5 minutes
db.Query().Model(&User{}).Cache(5*time.Minute).Where("id = ?", 1).First(&user)

// Cache with custom key
db.Query().Model(&User{}).Cache("user:1", 10*time.Minute).Where("id = ?", 1).First(&user)

// Invalidate cache
db.Query().Model(&User{}).CacheInvalidate("user:1")

// Bulk invalidation by tag
db.Query().Model(&User{}).Cache(time.Minute).CacheTags("users").Find(&users)
db.Query().CacheInvalidateTags("users")

// Configure a shared Redis backend and default TTL
client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
backend := cache.NewRedis(client)
db, err := neat.NewFromDSN(
    "sqlite://app.db",
    database.WithQueryCache(backend, time.Minute),
)
```

## Backend Contract

A backend implements ordered-expiration key/value storage plus tag invalidation:

```go
type Backend interface {
    Get(ctx context.Context, key string) ([]byte, bool, error)
    Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string) error
    Delete(ctx context.Context, key string) error
    InvalidateTags(ctx context.Context, tags ...string) error
    Generations(ctx context.Context, tags ...string) (map[string]uint64, error)
    SetIfGenerations(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string, expected map[string]uint64) (bool, error)
}
```

`cache.NewRedis(client)` adapts a `github.com/redis/go-redis/v9` client. Memcached or another shared store can be integrated by implementing this interface.

## Operational Notes

- Cache reads are bypassed inside transactions and for row-locking queries.
- Backend failures are logged and treated as cache misses; they do not replace database results with cache errors.
- Entries are serialized with `encoding/gob` and checked against the destination type before use.
- `cache.NewMemory()` is bounded to 1024 entries by default, uses least-recently-used eviction, and reclaims expired entries without requiring another lookup. `cache.NewMemoryWithLimit` tunes the bound.
- Redis stores each payload and its current tag identity in one Redis key so Redis eviction cannot separate them. Tag memberships carry expiry timestamps, are validated against that record before deletion, and expired memberships are pruned when tags are written/invalidated and periodically during other cache activity. Empty tag indexes are atomically unregistered after pruning, invalidation, deletion, and overwrite.
- Queries using eager-loaded relations, relation counts/existence, subqueries, unions, or unidentifiable join tables are not cached because writes can span additional tables or additional result shapes.
- Redis pruning is opportunistic rather than a background sweeper: idle expired members can remain in Redis until later cache activity touches or samples their tag.
- Raw `Exec` statements cannot be mapped reliably to model tables, so callers should invalidate keys or tags manually after raw writes. Custom-keyed payloads still carry credential/settings identity and are rejected across representations, while `CacheInvalidate` removes the shared custom key across roles and credential rotations.

## References

- Extracted from `dev/proposals/feature-requests.md` (item #2)
