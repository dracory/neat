# Query Analyzer

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Partially Done
**Priority**: Medium
**Impact**: High
**Effort**: Medium
**ROI**: High

## Description

Add query analysis and optimization recommendations.

## Rationale

- Performance tuning
- Slow query detection
- Best practices enforcement

## Implemented

- **Slow query detection** — `SlowThreshold` field on `DBConfig` (in milliseconds) configures the threshold. When a query exceeds it, a warning is emitted via the query helpers (`database/query/query_helpers.go`). See also the `Debug` toggle on `DBConfig`.
- **DSN redaction** — `redactDSN()` in `database/db.go` strips credentials from DSN strings for safe logging.
- **Query validation** — `validate()` in `database/query/query_helpers.go` checks for nil DB, missing table, and build errors before executing terminal methods.
- **Query log infrastructure** — `EnableQueryLog()` / `GetQueryLog()` / `FlushQueryLog()` / `DisableQueryLog()` in `database/db.go` capture executed queries as `orm.QueryLog` entries (`{Query, Bindings, Time}`). This is a raw per-query list with no aggregation — a foundation for the metrics work below. Successful queries and terminal execution failures are logged with fractional-millisecond durations.

## Not Yet Implemented

- EXPLAIN parsing and index recommendations — no EXPLAIN support exists anywhere in `database/`
- Query pattern detection
- Performance metrics aggregation (counts/durations grouped by query shape over the query log), including the monitoring work moved out of the completed query-optimization proposal
- The `.Explain()` and `.On("slowQuery", ...)` API shown below is still proposed, not implemented

## Proposed Features

```go
// EXPLAIN query analysis
analyzer := db.Query().Model(&User{}).Where("name = ?", "John").Explain()
analyzer.Suggestions() // "Add index on name column"

// Slow query detection
db.Query().SetSlowQueryThreshold(100 * time.Millisecond)
db.Query().On("slowQuery", func(q Query, duration time.Duration) {
    log.Printf("Slow query: %s took %v", q.ToSQL(), duration)
})
```

## Implementation Details

- EXPLAIN parsing
- Index recommendations
- Query pattern detection
- Performance metrics

## References

- Extracted from `dev/proposals/feature-requests.md` (item #20)
