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

- `Cache(ttl)` caches the next terminal read using a generated key derived from the SQL, bindings, destination type, connection, and database name.
- `Cache(key, ttl)` uses a caller-supplied key. `Cache()` and `Cache(key)` use the configured default TTL (five minutes unless overridden).
- `CacheInvalidate(keys...)` removes custom-keyed entries.
- `CacheTags(tags...)` attaches caller-defined tags, and `CacheInvalidateTags(tags...)` performs bulk invalidation.
- The primary table and simple joined tables are automatically tagged on every cached read. Successful `Create`, `InsertGetId`, `Save`, `Update`, `Delete`, `SoftDelete`, `HardDelete`, and soft-delete restore operations invalidate entries for the written table.
- Transactional writes defer cache invalidation until commit; rollback leaves existing entries intact.
- Cached terminal reads include `First`, `Find`, `Get`, `Scan`, `Count`, `Exists`, `Sum`, `Avg`, `Min`, `Max`, `Value`, and `Pluck`.
- `database/cache.Backend` is the pluggable backend interface. `database/cache.Memory` is the built-in in-memory backend and the default when caching is requested. `database/cache.Redis` is the built-in shared Redis backend.
- `database.WithQueryCache(backend, defaultTTL)` configures a shared backend and default TTL for a database instance.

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
}
```

`cache.NewRedis(client)` adapts a `github.com/redis/go-redis/v9` client. Memcached or another shared store can be integrated by implementing this interface.

## Operational Notes

- Cache reads are bypassed inside transactions and for row-locking queries.
- Backend failures are logged and treated as cache misses; they do not replace database results with cache errors.
- Entries are serialized with `encoding/gob` and checked against the destination type before use.
- Queries using eager-loaded relations, relation counts/existence, subqueries, unions, or unidentifiable join tables are not cached because writes can span additional tables.
- Raw `Exec` statements cannot be mapped reliably to model tables, so callers should invalidate keys or tags manually after raw writes.

## References

- Extracted from `dev/proposals/feature-requests.md` (item #2)
