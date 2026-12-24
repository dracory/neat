# Feature Requests Proposal

**Date**: June 1, 2026
**Last Reviewed**: November 29, 2026
**Status**: Open for Discussion

## Overview

This document is an index of proposed feature improvements for Neat ORM. Each feature has been extracted into its own proposal file for detailed discussion. The proposals aim to enhance developer experience, close feature gaps with competing ORMs, and expand Neat's capabilities.

## Status Legend

- **Not Started** — no implementation exists; the proposal is fully relevant
- **Partially Done** — some sub-features are implemented; remaining work is listed in the proposal file
- **Completed** — implemented; the proposal has been moved to `completed/`
- **Rejected** — dropped from the roadmap with rationale

## Priority Matrix

Updated November 29, 2026 to reflect current implementation status. A codebase audit on that date confirmed every status below — no proposal marked open or partial turned out to be secretly completed.

| # | Feature | Status | Priority | Impact | Effort | ROI |
|---|---------|--------|----------|--------|--------|-----|
| 1 | [ManyToMany Relationships](many-to-many-relationships.md) | Not Started | High | High | High | High |
| 2 | [Query Caching](query-caching.md) | Not Started | Medium | Medium | Medium | Medium |
| 3 | [Advanced Scopes](completed/advanced-scopes.md) | Completed | — | — | — | — |
| 4 | [Better Error Messages](completed/better-error-messages.md) | Completed | — | — | — | — |
| 6 | [CLI Tools](cli-tools.md) | Not Started | Medium | High | Medium | High |
| 7 | [Query Optimization](query-optimization.md) | Partially Done | High | High | Medium | High |
| 8 | [Benchmark Suite](completed/benchmark-suite.md) | Completed | — | — | — | — |
| 11 | [Property-Based Testing](completed/property-based-testing.md) | Completed | — | — | — | — |
| 12 | [Snapshot Testing](snapshot-testing.md) | Not Started | Low | Medium | Low | Medium |
| 15 | [Database-Specific Features](database-specific-features.md) | Partially Done | Medium | High | High | Medium |
| 16 | [Event System](completed/event-system.md) | Completed | — | — | — | — |
| 17 | [Validation](validation.md) | Not Started | Medium | High | Medium | High |
| 20 | [Query Analyzer](query-analyzer.md) | Partially Done | Medium | High | Medium | High |
| — | [Driver-Specific JSON Grammar](driver-specific-json-query-support.md) | Proposal | Medium | Medium | High | Medium |

### Rejected Features

- **Sequelize Compatibility (#9)**: Sequelize is a JavaScript/Node.js ORM. A compatibility layer in a Go ORM is not meaningful. Django-style sugar methods (`Filter`, `Exclude`) were implemented instead — see `dev/proposals/completed/sugar-methods-for-django-compatibility.md`.
- **TypeORM Compatibility (#10)**: TypeORM is a TypeScript ORM. Same reasoning as above — not applicable to a Go codebase.
- **IDE Support (#5)**: High effort for a Go ORM where `gopls` already provides strong autocomplete. A custom language server is a large undertaking with limited payoff versus core ORM work.
- **Admin Panel (#18)**: High effort with low ROI for a Go ORM. Better suited as a separate project. Existing tools (pgAdmin, Adminer, TablePlus) cover most admin needs.
- **Schema Inspector (#19)**: External tools (DBeaver, TablePlus, dbdiagram.io) already do this well. Medium effort for functionality that overlaps with mature existing tools.
- **Migration Guides (#13)**: Covered by the 18 side-by-side comparison pages in `docs/comparison/` and the completed sugar-methods proposals.
- **Interactive Examples (#14)**: Covered by the 27 runnable examples in `examples/`.

---

## Implementation Roadmap

Updated August 25, 2026. Completed and rejected items are excluded.

### Phase 1 (Quick Wins - Low Effort, High Impact)
- [Snapshot Testing](snapshot-testing.md)

### Phase 2 (Core Features - Medium Effort, High Impact)
- [ManyToMany Relationships](many-to-many-relationships.md)
- [CLI Tools](cli-tools.md)
- [Query Optimization](query-optimization.md) (remaining: N+1 batching — eager loading currently fires one query per parent record; join optimization; surfaced relation errors)
- [Validation](validation.md)
- [Query Analyzer](query-analyzer.md) (remaining: EXPLAIN parsing, metrics aggregation over the existing query log)

### Phase 3 (Enhanced Experience - Medium/High Effort)
- [Query Caching](query-caching.md)
- ~~Benchmark Suite~~ — completed (moved to `completed/`)
- [Database-Specific Features](database-specific-features.md) (remaining: JSONB arrays, FTS5, spatial)
- [Driver-Specific JSON Grammar](driver-specific-json-query-support.md) (Oracle/SQL Server JSON support)

---

## Recently Completed (Since Last Review)

- **Property-based testing** — query-builder gopter properties, SQL-injection fuzz coverage, dialect-aware placeholder lexing, and numbered placeholder/callback binding fixes (see `dev/proposals/completed/property-based-testing.md`)
- **Better error messages** — failed queries now record execution timing, debug failures include normalized query shape plus duration and stack traces, and production redaction remains intact (see `dev/proposals/completed/better-error-messages.md`)
- **Write operations: table inference and Valuer on nil values** — `Create`, `Save`, `Update`, `Delete`, and related write ops resolve the table from `TableName()` or struct name without `.Model()`, and nil `driver.Valuer` fields are bound (see `dev/proposals/completed/write-ops-model-inference-and-valuer.md`)
- **Embedded filesystem support** — CSVDB, JSONDB, XMLDB drivers now accept `embed.FS` via `ConnectionConfig.FS` field (see `dev/proposals/completed/embedded-flat-file-sources.md`)
- **Driver constants refactoring** — All driver string literals replaced with `contracts.Driver*` constants for type safety
- **CockroachDB integration tests** — 37 test files covering full query builder surface
- **TiDB integration tests** — 48 test files
- **Turso integration tests** — 37 test files
- **Oracle integration** — Schema introspection and query lock tests fixed (see `docs/implementation/gaps.md`)

---

## Open Questions

1. Should we prioritize ManyToMany over Query Caching? — **Still open. ManyToMany remains the highest-impact missing feature.**
2. Should CLI tools be part of core or a separate package? — **Still open.**
3. What validation library should we use or build our own? — **Still open.**
4. Should we support multiple cache backends out of the box? — **Still open.**
5. Should driver-specific JSON grammar be a separate package or integrated into the query builder? — **Still open.**

---

## References

- GORM Documentation: https://gorm.io/docs/
- Django ORM Documentation: https://docs.djangoproject.com/en/stable/topics/db/queries/
- Laravel Eloquent Documentation: https://laravel.com/docs/eloquent
