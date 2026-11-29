# Database-Specific Features

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Partially Done
**Priority**: Medium
**Impact**: High
**Effort**: High
**ROI**: Medium

## Description

Add support for database-specific features.

## Rationale

- Leverage database capabilities
- Better performance for specific databases
- Feature parity with native drivers

## Implemented

- JSON query methods (`WhereJsonContains`, `WhereJsonContainsKey`, `WhereJsonLength`) with per-dialect SQL for SQLite/Turso/Array (`json_extract`, `json_type`, `json_array_length`), MySQL (`JSON_CONTAINS`, `JSON_CONTAINS_PATH`, `JSON_LENGTH`), and PostgreSQL (`->` paths, `@> ?::jsonb` containment, `jsonb_array_length`) — implemented inline in `database/query/query_where.go`
- JSON path updates (`JSON_SET` / `json_set`) in `database/query/builder_update.go` for MySQL and SQLite-compatible dialects
- Schema grammars for PostgreSQL, MySQL, SQLite, SQL Server, and Oracle with column type support (JSONB, fulltext indexes)
- Spatial column types (`Geometry`, `Point`, `LineString`, `Polygon`, etc.) with SRID support in the PostgreSQL schema grammar — column types only; no spatial query operators or spatial index support
- `jsonb` schema column type for PostgreSQL (`Blueprint.Jsonb()`)
- Open proposal for driver-specific JSON grammar at `dev/proposals/driver-specific-json-query-support.md`
- Integration tests for JSON queries across MySQL, PostgreSQL, SQLite, CockroachDB, and TiDB
- CockroachDB and TiDB integration test suites (37 and 48 test files respectively)
- Turso integration test suite (37 test files)
- Embedded filesystem (embed.FS) support for CSVDB, JSONDB, XMLDB drivers
- Driver constants (`contracts.Driver*`) replacing string literals throughout the codebase for type-safe driver references

## Remaining Work

- PostgreSQL: native array column types and array operators (`ANY`, `&&`, `array_length`) — note `WhereAny`/`WhereAll`/`WhereNone` are plain multi-column AND/OR combinators, not array operations despite their names; full-text search
- MySQL: Spatial functions, window functions
- SQLite: FTS5 — the schema grammar fulltext compile methods in `database/schema/grammars/sqlite.go` are currently no-op stubs (silent no-ops), there is no virtual-table schema API and no `MATCH` query grammar; R-Tree; generated columns
- SQL Server: Spatial data, hierarchyid
- Spatial query operators and spatial indexes (PostGIS `ST_*` functions, GiST indexes) — today only raw SQL escape hatches exist
- Driver-specific JSON grammar for Oracle and SQL Server (see `driver-specific-json-query-support.md`) — Oracle and SQL Server currently fall through to MySQL-style JSON syntax, which is invalid on both
- Feature detection and fallback for unsupported databases

## Proposed Features

- PostgreSQL: JSONB operators, array operations, full-text search
- MySQL: Full-text search, spatial functions, window functions
- SQLite: FTS5, R-Tree, generated columns
- SQL Server: Spatial data, hierarchyid

## Implementation Details

- Database-specific query methods
- Type-safe operators
- Feature detection
- Fallback for unsupported databases

## References

- Extracted from `dev/proposals/feature-requests.md` (item #15)
- Related proposal: `dev/proposals/driver-specific-json-query-support.md`
