# Better Error Messages

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Completed
**Priority**: High
**Impact**: High
**Effort**: Low
**ROI**: Very High

## Description

Improve error messages with SQL context and debugging information while preserving production error redaction.

## Rationale

- Current errors can be cryptic
- Hard to debug complex queries
- Improves developer productivity
- SQL text and bound parameter values must not leak in production errors

## Implemented

- Runtime debug toggle via `EnableDebug()` / `DisableDebug()` / `IsDebug()` in `database/query/query_debug.go`
- Error sanitization that strips SQL details in production and logs full errors in debug mode (`database/query/error_sanitizer.go`)
- Thread-safe debug state
- `validate()` method in `database/query/query_helpers.go` provides structured error messages for common issues (nil DB, missing table, build errors)
- `SlowThreshold` field on `DBConfig` for slow query detection with warning emission
- `redactDSN()` in `database/db.go` strips credentials from DSN strings in error messages
- Production errors return a fixed `database operation failed` message via `redactedError` in `database/query/error_sanitizer.go`, while `Unwrap()` preserves the original error for `errors.Is`/`errors.As` — resolves Finding #4 (CWE-209) in `docs/security-review.md`
- Terminal query execution errors are wrapped as `failed to execute <op> query: %w` and passed through the centralized `failQuery()` failure path
- Context cancellation/timeout errors are never redacted
- Failed queries are passed through `logQuery()`, so query-log entries include execution duration even when execution fails
- Query durations are tracked with fractional-millisecond precision instead of whole milliseconds
- Debug-mode failure logs use the form `[failed query <ms>] <normalized query shape>: <error>`
- Debug-mode returned errors include:
  - the original wrapped error
  - a normalized query shape
  - execution duration in milliseconds
  - a compact stack trace
- Query shapes normalize whitespace, strip SQL comments, replace string/numeric/dollar-quoted literals with `?`, preserve positional placeholders such as `$1` and `:1`, preserve quoted identifiers only where identifier quoting is unambiguous for the dialect, and cap very long shapes
- Query failure handling is wired through the primary terminal execution paths, including reads, aggregates, writes, raw `Exec`, pagination, chunking, cursors, `InsertGetId`, eager relation loading, and row scan/iteration failures after successful query execution
- Regression coverage in `database/query/query_error_context_test.go` verifies failure-path timing, debug query shape/duration/stack traces, production redaction, logger output, and context cancellation preservation

## Security Boundary

Embedding raw SQL query text and bound parameter values in production error messages is deliberately not planned. The security review (`docs/security-review.md`, Finding #4) classifies this as CWE-209 information exposure.

Debug-mode additions expose only the normalized query shape. Inline string, numeric, and dollar-quoted literals are replaced with `?`; bound parameter values are never added to the shape. Production mode continues to return the fixed redacted error message for SQL-related failures.

## Resulting Debug Output

```go
q := db.Query().Model(&User{}).Where("name = ?", "John")
q.EnableDebug()
err := q.First(&user)

// Logger output:
// [failed query 0.5ms] SELECT * FROM users WHERE name = ? LIMIT ?: failed to execute query: <driver error>

// Returned error text:
// failed to execute query: <driver error>
// query shape: SELECT * FROM users WHERE name = ? LIMIT ?
// duration: 0.5ms
// stack trace:
// github.com/dracory/neat/database/query.(*Query).First
//     database/query/query_first.go:...
```

## Implementation Details

- `failQuery()` in `database/query/query_helpers.go` centralizes failure logging, timing, debug enrichment, and production sanitization
- `queryError` implements `Unwrap()` and exposes `QueryShape()`, `DurationMs()`, and `StackTrace()` methods for programmatic inspection
- `normalizeQueryShape()` provides conservative SQL shape normalization without a dialect-specific parser; dialect information is only used to decide whether double-quoted text can safely be treated as an identifier
- `captureStackTrace()` uses `runtime.Callers`/`runtime.CallersFrames` and is only attached in debug mode
- `sanitizeErrorInternal()` prevents duplicate debug logging: query execution failures emit the purpose-built failed-query entry, while other sanitized errors keep the existing generic debug entry

## References

- Extracted from `dev/proposals/feature-requests.md` (item #4)
- Security constraint: `docs/security-review.md` Finding #4 (CWE-209)
