# Snapshot Testing

**Date**: June 1, 2026
**Last Reviewed**: December 31, 2026
**Status**: Completed
**Priority**: Low
**Impact**: Medium
**Effort**: Low
**ROI**: Medium

## Description

Add snapshot testing for query results and migrations.

## Rationale

- Regression testing for queries
- Migration schema validation
- Test data management

## Proposed API

```go
// Query result snapshots
assert.QuerySnapshot(t, db.Query().Model(&User{}).Where("id = ?", 1))

// Migration schema snapshots
assert.SchemaSnapshot(t, migration)
```

## Implemented

- `support/assert.QuerySnapshot` executes a query, captures the generated SQL, column labels, and positional result rows, and compares them with a deterministic JSON snapshot. Positional rows preserve duplicate column labels in joined queries.
- `support/assert.SchemaSnapshot` runs `migration.Up()` against the migration's injected schema, introspects tables, columns, indexes, foreign keys, and views, and compares the deterministic metadata with a JSON snapshot.
- Snapshots are stored under `testdata/snapshots` by default. File names use sanitised readable test names plus a collision-resistant hash of the exact test/snapshot identity; names can be customised with `assert.WithSnapshotName`, and the directory can be customised with `assert.WithSnapshotDirectory`.
- Snapshot JSON is stable and versioned. Tables, indexes, foreign keys, and views are sorted where database order is not semantically important; column order is preserved because it is part of the schema.
- `UPDATE_SNAPSHOTS=true` (or `1`/`yes`) creates and refreshes snapshots. Without that variable, assertions are read-only, so CI fails on missing or outdated snapshots.
- Unit coverage exercises query snapshots, schema snapshots, missing snapshots, mismatches, updates, collision-resistant naming, duplicate column labels, physical prefixed tables, schema-qualified metadata lookup, and deterministic schema metadata.

## Usage

```go
import "github.com/dracory/neat/support/assert"

func TestUserQuery(t *testing.T) {
    db := newTestDatabase(t)
    seedUsers(t, db)

    assert.QuerySnapshot(t,
        db.Query().Model(&User{}).Where("id = ?", 1),
    )
}

func TestCreateUsersMigration(t *testing.T) {
    db := newTestDatabase(t)
    migration := &CreateUsersTable{}
    migration.SetSchema(db.Schema())

    assert.SchemaSnapshot(t, migration)
}
```

Use deterministic fixtures and explicit `ORDER BY` clauses when row order matters. Use an isolated test database for schema snapshots because `SchemaSnapshot` runs the migration.

Create or refresh snapshots locally:

```bash
UPDATE_SNAPSHOTS=true go test ./...
```

Do not set `UPDATE_SNAPSHOTS` in CI. Normal test runs then act as the CI/CD integration: missing or changed snapshots fail the test suite.

## Original Implementation Details

- Snapshot file format
- Update mechanism
- CI/CD integration

## References

- Extracted from `dev/proposals/feature-requests.md` (item #12)
