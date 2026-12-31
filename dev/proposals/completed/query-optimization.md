# Query Optimization

**Date**: June 1, 2026
**Last Reviewed**: December 31, 2026
**Status**: Completed
**Priority**: High
**Impact**: High
**Effort**: Medium
**ROI**: High

## Description

Add automatic query optimization features centered on correct, batched eager loading.

## Rationale

- Prevent N+1 query problems
- Improve eager-loading efficiency
- Preserve correctness for constraints, soft deletes, custom table names, and failing relation queries

## Implemented

- Batched eager loading in `database/query/query_relations_batch.go`:
  - belongs-to, has-one, and has-many relations collect parent keys and use `IN` queries instead of one query per parent
  - many-to-many relations use one pivot-membership query plus one related-model query per key batch instead of two queries per parent
  - large key lists are split into dialect-safe batches
- Nested eager-loading paths such as `With("Posts.Comments")`; each tree level is batched across all loaded parents
- Multiple independent relation names in one call, such as `With("Posts", "Profile")`
- True has-one loading when the foreign key is on the child table, while retaining belongs-to loading when the foreign key is on the parent
- `TableName()` is honored for related models; conventional relation-name/type-name fallback remains for models without a custom table name
- Unknown or malformed relation names return errors instead of being silently skipped
- Relation query, scan, and row-iteration errors are returned to the caller
- Related-model soft-delete filtering and global scopes are applied automatically; the parent query's explicit soft-delete mode is propagated to relation queries
- Relation constraints and scopes are grouped before the mandatory membership predicate, so `OrWhere` cannot escape the parent filter
- `WithCount()` / `WithExists()` resolve custom relation table names, apply related-model soft-delete filters, group constraint expressions, and avoid treating computed count/exists fields as real selected columns
- Connection pool configuration remains available through `PoolConfig` and the underlying `*sql.DB`; no `db.SetMaxOpenConns` ORM facade was added

## Constraint Semantics

`Limit` and `Offset` inside a relation constraint retain their previous per-parent meaning. Because one batched `IN` query cannot express an independent row limit for every parent portably, relations using those clauses intentionally fall back to one relation query per parent. Relations without `Limit`/`Offset` use the batched path. Many-to-many relations with ordering constraints also use a per-parent membership subquery when necessary so ordering is not split across key batches.

## Out of Scope

- Automatic join collapsing was deliberately not implemented. Joining multiple has-many relations multiplies rows, while batched eager loading already solves the N+1 problem without that correctness risk.
- Performance monitoring and metrics aggregation belong to `query-analyzer.md`.
- Connection-pool health checks and recommendations are tracked separately in `connection-pool-health.md`.

## API Examples

```go
// Batched nested eager loading.
db.Query().Model(&User{}).With("Posts.Comments").Find(&users)

// Multiple independent relations.
db.Query().Model(&User{}).With("Posts", "Profile").Find(&users)

// Constrained eager loading. OR constraints remain inside the relation filter.
db.Query().Model(&User{}).With("Posts", func(q orm.Query) orm.Query {
    return q.Where("published", true).OrWhere("author_id", user.ID)
}).Find(&users)

// Pool settings are configured through PoolConfig or database/sql.
config.Pool = neat.PoolConfig{MaxOpenConns: 25, MaxIdleConns: 10}
sqlDB, err := db.Query().DB()
sqlDB.SetConnMaxLifetime(5 * time.Minute)
```

## Acceptance Criteria

- Loading `Posts.Comments` for 100 users takes exactly three queries when all IDs fit in one batch: the user query, one post query, and one comment query.
- Loading a many-to-many relation takes at most two additional queries per key batch: one pivot query and one related-model query.
- A missing table, bad column, scan failure, unknown relation, or malformed relation path returns an error.
- Soft-deleted related rows are excluded by default and included only when the query explicitly asks for them.
- A relation constraint using `OrWhere` cannot match rows outside the required parent membership predicate.
- A `Limit` or `Offset` inside a relation constraint applies per parent, preserving the pre-batching behavior.
- `WithCount` and `WithExists` use `TableName()` when available and exclude soft-deleted rows by default.

## References

- Implementation plan: `dev/plans/query-optimization.md`
- Query monitoring proposal: `dev/proposals/query-analyzer.md`
- Connection pool health proposal: `dev/proposals/connection-pool-health.md`
- Extracted from `dev/proposals/feature-requests.md` (item #7)
