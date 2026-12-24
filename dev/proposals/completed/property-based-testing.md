# Property-Based Testing

**Date**: June 1, 2026
**Last Reviewed**: December 22, 2026
**Status**: Completed
**Priority**: Medium
**Impact**: Medium
**Effort**: Medium
**ROI**: Medium

## Description

Add property-based tests for query builder.

## Rationale

- Catches edge cases
- Validates query correctness
- Prevents SQL injection

## Proposed Tests

- Query builder commutativity
- WHERE clause associativity
- JOIN order independence
- Parameter binding correctness

## Implementation Details

- Use `quicktest` or `gopter`
- Property definitions for query operations
- Fuzz testing for SQL injection

## Implemented

- `database/query/builder_property_test.go` adds gopter properties for orthogonal query-builder call commutativity, WHERE commutativity and associativity, INNER JOIN order independence, and parameter binding order/count across SQLite, MySQL, PostgreSQL, SQL Server, and Oracle placeholder styles. INNER JOINs are covered because outer JOIN order is semantically significant.
- `FuzzWhereSingleValueBinding` adds Go fuzz coverage for injection-shaped single-value WHERE inputs and verifies values remain bound rather than interpolated.
- `database/query/builder_placeholder.go` adds dialect-aware lexical placeholder replacement that skips question marks inside quoted literals, quoted identifiers, nested block comments, PostgreSQL dollar-quoted strings, and Oracle alternative quoted strings without mistaking PostgreSQL array brackets or dollar-sign identifiers for quoted text. PostgreSQL clauses use bind arity plus significant-token analysis to distinguish JSON `?`/`?|`/`?&` operators—including bare columns, escaped keys, qualified columns, unreserved keyword-shaped columns such as `filter`, and tokens separated by comments—from bind markers. Expanded IN-list values remain question-mark slots until final dialect numbering, so they cannot consume JSON operators as parameters. It also recognizes MySQL backslash-escaped quotes and SQLite-style bracketed identifiers for the Turso and Array dialects.
- Fixed PostgreSQL SELECT placeholder numbering so WHERE placeholders continue after SELECT, FROM, and JOIN bindings instead of restarting at `$1`. Fuzzing also exposed and fixed byte-wise case-insensitive WHERE operator matching so non-UTF-8 input cannot shift operator offsets or panic.
- Nested SELECT subqueries now compile through a dialect-preserving question-mark placeholder adapter so numbered placeholders remain sequential across subquery boundaries. Table and HAVING callback templates consume their original placeholder slots in argument order, so inserted subquery placeholders cannot capture later template slots.
- `database/query/builder_placeholder_test.go` covers placeholder replacement edge cases, dialect-specific lexing regressions, callback template slot ordering, the PostgreSQL quoted-literal regression, and nested-subquery renumbering.

## References

- Extracted from `dev/proposals/feature-requests.md` (item #11)
