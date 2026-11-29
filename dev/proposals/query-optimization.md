# Query Optimization

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Partially Done
**Priority**: High
**Impact**: High
**Effort**: Medium
**ROI**: High

## Description

Add automatic query optimization features.

## Rationale

- Prevent N+1 query problems
- Improve eager loading efficiency
- Connection pool recommendations

## Implemented

- Eager loading via `With()` in `database/query/query_relations.go`, including nested eager loading (e.g. `With("Posts.Comments")`) — **note**: as of November 29, 2026 this executes one query per parent record per relation (the classic N+1 pattern); there is no batching yet
- `Without()` to remove relations from eager loading
- `WithCount()` / `WithExists()` — implemented as correlated subqueries in the SELECT clause
- Connection pool configuration on the database layer
- `ConnectionConfig` now uses type-safe `contracts.Driver` instead of string literals for driver references

## Remaining Work

- Automatic query batching to prevent N+1 across collections — `loadRelationsWithConn` in `database/query/query_relations.go` currently loops over each parent record and fires a separate `WHERE fk = ?` query per record; it should instead collect all parent IDs and issue one `WHERE fk IN (?)` query per relation, then distribute rows. This is the highest-impact gap.
- Automatic join optimization (collapse `With` into a single query where possible)
- Relation-load errors are silently swallowed in `query_relations.go` (`continue` on error) — they should surface or at least be configurable
- Connection pool health checks and recommendations
- Performance monitoring hooks

## Proposed Features

```go
// Automatic query batching
db.Query().Model(&User{}).With("Posts.Comments").Find(&users)
// Automatically batches queries instead of N+1

// Eager loading optimization
db.Query().Model(&User{}).With("Posts", "Profile").Find(&users)
// Optimizes to single query with joins where possible

// Connection pool recommendations
db.SetMaxOpenConns(25)
db.SetMaxIdleConns(10)
db.SetConnMaxLifetime(5 * time.Minute)
```

## Implementation Details

- Query batching for eager loading
- Automatic join optimization
- Connection pool health checks
- Performance monitoring

## References

- Extracted from `dev/proposals/feature-requests.md` (item #7)
