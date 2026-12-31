# Connection Pool Health

**Date**: December 31, 2026
**Status**: Not Started
**Priority**: Medium
**Impact**: Medium
**Effort**: Medium
**ROI**: Medium

## Description

Add connection-pool health inspection and recommendations on top of the existing `PoolConfig` and `database/sql` pooling support.

## Rationale

Neat already forwards pool settings to `*sql.DB`, but it does not help operators detect exhausted pools, excessive wait times, stale connections, or settings that conflict with database/server limits. This concern is operational rather than part of eager-loading query optimization, so it is tracked independently.

## Proposed Features

- Read-only pool health snapshot built from `sql.DBStats`
- Optional ping/connection acquisition health check with timeout
- Recommendations for common conditions such as persistent `WaitCount` growth, `MaxIdleClosed` churn, `MaxLifetimeClosed` churn, and `OpenConnections` repeatedly reaching `MaxOpenConns`
- Conservative documentation guidance for SQLite-like drivers that are pinned to one connection

## Possible API

```go
health, err := db.Query().PoolHealth()
if err != nil {
    return err
}
for _, recommendation := range health.Recommendations {
    log.Println(recommendation)
}
```

The exact API should be reviewed before implementation; it may belong on the database/ORM wrapper rather than the fluent query builder.

## Acceptance Criteria

- Health checks never mutate pool configuration automatically.
- Metrics come from `sql.DBStats` without requiring additional background connections.
- Recommendations identify evidence and do not claim a single universally correct pool size.
- SQLite/local-file driver behavior is documented separately from network database behavior.
