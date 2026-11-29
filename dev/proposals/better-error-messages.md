# Better Error Messages

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Partially Done
**Priority**: High
**Impact**: High
**Effort**: Low
**ROI**: Very High

## Description

Improve error messages with SQL context and debugging information.

## Rationale

- Current errors can be cryptic
- Hard to debug complex queries
- Improves developer productivity

## Implemented

- Runtime debug toggle via `EnableDebug()` / `DisableDebug()` / `IsDebug()` in `database/query/query_debug.go`
- Error sanitization that strips SQL details in production and logs full errors in debug mode (`database/query/error_sanitizer.go`)
- Thread-safe debug state
- `validate()` method in `database/query/query_helpers.go` provides structured error messages for common issues (nil DB, missing table, build errors)
- `SlowThreshold` field on `DBConfig` for slow query detection with warning emission
- `redactDSN()` in `database/db.go` strips credentials from DSN strings in error messages
- Production errors return a fixed `database operation failed` message via `redactedError` in `database/query/error_sanitizer.go`, while `Unwrap()` preserves the original error for `errors.Is`/`errors.As` — resolves Finding #4 (CWE-209) in `docs/security-review.md`
- All terminal query errors are wrapped as `failed to execute <op> query: %w` and passed through `sanitizeError`
- Context cancellation/timeout errors are never redacted

## Remaining Work

- **Deliberately not planned**: embedding SQL query text and bound parameter values in returned error messages. The security review (`docs/security-review.md`, Finding #4) classifies this as CWE-209 information exposure. Any future addition must be debug-mode-only or expose only the normalized query shape, never parameter values.
- Execution time tracking for failed queries — `logQuery` currently runs only on the success path, so failed queries are never logged or timed at all
- Logging failed queries in debug mode with duration and normalized query shape
- Stack traces for query errors

## Proposed Improvements

```go
// Before: "SQL error: near 'WHERE'"
// After: "SQL error: near 'WHERE' in query: SELECT * FROM users WHERE name = ? AND"

// Debug mode
db.Debug().Query().Model(&User{}).Where("name = ?", "John").First(&user)
// Output: [SQL] SELECT * FROM users WHERE name = 'John' LIMIT 1 [0.5ms]
```

## Implementation Details

- SQL query context in errors
- Parameter values in error messages
- Debug mode with query logging
- Execution time tracking
- Stack traces for query errors

## References

- Extracted from `dev/proposals/feature-requests.md` (item #4)
