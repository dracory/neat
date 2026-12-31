# Changelog

All notable changes to this project will be documented in this file.

## Breaking Changes

This section documents breaking changes and provides migration guides. Most Neat ORM development has been additive, but when breaking changes occur, they will be documented here with concrete migration examples.

### Versioning Policy

- **Major version (X.0.0)**: Breaking changes to the public API surface
- **Minor version (0.X.0)**: New features, backward-compatible additions
- **Patch version (0.0.X)**: Bug fixes, internal improvements

The primary public API surface is defined in `contracts/database/orm/`. Changes to these interfaces are considered breaking changes.

### Migration Guide Template

When a breaking change is introduced, it will be documented following this format:

#### [Change Description]

**Version**: YYYY-MM-DD

**Impact**: Description of what changed

**Migration**: Step-by-step migration guide with code examples

```go
// Before (old code)
oldCode()

// After (new code)
newCode()
```

### Current Breaking Changes

#### `Query` interface adds `Validate`

**Version**: 2026-12-31

**Impact**: `contracts/database/orm.Query` now includes `Validate(groups ...string) error` for built-in model validation. Applications using Neat's built-in query implementation need no changes. Custom implementations of the `Query` interface must add the method to satisfy the updated contract.

**Migration**:

```go
// Add this method to custom Query implementations. If the implementation
// does not support validation, return an explanatory error.
func (q *CustomQuery) Validate(groups ...string) error {
    return errors.New("model validation is not supported")
}
```

#### `GenerateID` removed in favour of stdlib `uuid`; `support/uid` removed; `ShortID` renamed to `StringID`

**Version**: 2026-10-16

**Impact**: `neat.GenerateID()` has been **removed** — call `uuid.NewV7().String()` from the `uuid` package added to the Go standard library in **Go 1.27** (`import "uuid"`, no third-party dependency required) instead. UUIDv7 strings are 36 characters, remain time-ordered and lexicographically sortable, and add cross-process uniqueness. The `support/uid` package (`GenerateShortID`, `SafeShortID`, `NormalizeID`, `IsShortID`, and the `*EncodedLength` constants) has been **removed** — importing it is now a compile error. `Blueprint.ShortID()` has been **renamed to `Blueprint.StringID()`** and now creates a `VARCHAR(36)` column (was `VARCHAR(21)`); the `orm.ShortID` embed has been **renamed to `orm.StringID`**. String-primary-key models are populated with UUIDv7 strings on `Create`. Migration tracker record IDs are also UUIDv7; `trackerIDRank` still recognises legacy short-ID schemes when ordering historical tracker rows. Any code asserting `len(id) == 14`, relying on the vowel-free Base16 alphabet, or storing generated IDs in columns narrower than 36 characters must be updated.

**Migration**:

```go
// Before (old code)
import "github.com/dracory/neat/support/uid"
id := neat.GenerateID()       // 14-char short ID
id := uid.GenerateShortID()
if len(id) != 14 { /* reject */ }

// After (new code)
import "uuid"
id := uuid.NewV7().String()   // e.g. "019a05d8-7f1e-7c3a-9d2b-1f4e6a8c0e2f"
if _, err := uuid.Parse(id); err != nil { /* reject */ }
```

#### Removed `Schema.Register()` and `Schema.Migrations()`

**Version**: 2026-06-16

**Impact**: The `Schema` contract no longer exposes migration registration. The `Register([]MigrationInterface)` and `Migrations() []MigrationInterface` methods have been removed from `contracts/database/schema.Schema`, and the legacy `database/schema/migration_manager.go` has been deleted. The `migrator` package is the sole supported migration runner.

**Migration**:

```go
// Before (old code)
schema := db.Schema()
schema.Register(migrations)
for _, m := range schema.Migrations() {
    _ = m.Up()
}

// After (new code)
import "github.com/dracory/neat/database/migrator"

s := migrator.NewMigrator(db)
s.AddMigrations(migrations)
_ = s.Up(ctx)
```

#### `GenerateID` / `GenerateShortID` output changed from 11 to 14 characters

**Version**: 2026-10-16

**Impact**: `neat.GenerateID()`, `support/uid.GenerateShortID()`, and the new `support/uid.SafeShortID()` now return 14-character vowel-free Base16 IDs (alphabet `0123456789bcdfgh`) instead of 11-character Crockford Base32 IDs. The generator was rewritten in-place to a lock-free atomic CAS loop (no mutex, no sleeping, tolerates backwards clock steps). IDs remain time-ordered and lexicographically sortable. `support/uid.IsShortID` still accepts 11-character legacy IDs (and now also 14). Any code asserting `len(id) == 11` or relying on the Crockford alphabet must be updated.

**Migration**:

```go
// Before (old code)
if len(id) != 11 { /* reject */ }

// After (new code)
if len(id) != 14 { /* reject */ }
// or use uid.IsShortID(id), which accepts 11, 14, and 21 chars
```

## [Unreleased]

### Added
- CSVDB driver (`csvdb`) — query a directory of CSV files as database tables with automatic type inference, BOM stripping, duplicate column detection, ragged row validation, table name collision detection, MaxCSVRows limit, and transaction-wrapped bulk loading
- CSVDB integration tests (`integration_tests/csvdb/`) — query, JOIN, aggregate, and type inference tests
- CSVDB example (`examples/csvdb-driver/`) — working example with sample CSV data
- JSONDB driver (`jsondb`) — query a directory of JSON/JSONL/NDJSON files as database tables with automatic type inference, duplicate column detection, table name collision detection, MaxJSONRows limit, and transaction-wrapped bulk loading
- JSONDB integration tests (`integration_tests/jsondb/`) — query, JOIN, aggregate, and type inference tests
- JSONDB example (`examples/jsondb-driver/`) — working example with sample JSON/JSONL data
- XMLDB driver (`xmldb`) — query a directory of XML files as database tables with attributes and leaf elements mapped to columns, automatic type inference, duplicate column detection, table name collision detection, MaxXMLRows limit, and transaction-wrapped bulk loading
- XMLDB integration tests (`integration_tests/xmldb/`) — query, JOIN, aggregate, and type inference tests
- XMLDB example (`examples/xmldb-driver/`) — working example with sample XML data
- GODB driver (`godb`) — query compiled-in Go data slices (`[]Struct`, `[]map[string]any`) as database tables via the `Tables` config field, with no file I/O, no parsing, and direct Go-type-to-SQLite-type mapping; supports both `godb.Tables` map and `[]godb.Table` slice config styles
- `support/arraysource.ConvertSliceToRows` — exported non-generic helper for converting `any`-typed data slices to `[]map[string]any`, reusing the existing struct-to-row reflection logic (tag priority `db` > `neat` > `gorm` > snake_case, embedded structs flattened, association fields skipped)
- Widened `database/driver/schemainfer.go` (`inferGoValueType`, `convertGoValue`) to support the full set of Go basic types (`int`/`int8`-`int64`, `uint`/`uint8`-`uint64`, `float32`/`float64`, `[]byte`, `json.RawMessage`, `*time.Time`) — a strict superset of the previous `int64`/`float64`-only logic, with no behavioral change for JSONDB/XMLDB
- Embedded filesystem support for CSVDB, JSONDB, and XMLDB drivers — pass `embed.FS` / `fs.FS` via the `FS` field on `ConnectionConfig` to query CSV/JSON/JSONL/NDJSON/XML files compiled into the Go binary
- FS-backed source constructors: `NewCsvFSSource`, `NewCsvFSSourceWithDelimiter`, `NewJsonFSSource`, `NewXmlFSSource` — read individual embedded files as array-backed data sources
- Embedded FS integration tests (`integration_tests/csvdb_embedded/`, `integration_tests/jsondb_embedded/`, `integration_tests/xmldb_embedded/`) — basic query, WHERE, JOIN, and connection caching tests using real `embed.FS`
- GODB integration tests (`integration_tests/godb/`) — query, JOIN, aggregate, type preservation, NULL handling, and both config styles
- GODB example (`examples/godb-driver/`) — working example with sample struct-slice data demonstrating WHERE, JOIN, and aggregate queries
- Observer pattern for model lifecycle events
- Soft delete functionality with SoftDeletes struct
- Max-date sentinel soft delete strategy (SoftDeletesMaxDate, DeletedAtMaxDate) for NOT NULL column compatibility
- SoftDeleteStrategy interface for custom soft delete implementations
- Model associations (BelongsTo, HasMany, HasOne)
- Eager and lazy loading (With, Load, LoadMissing)
- ToSql interface for SQL generation without execution
- Schema builder integration from eloquent
- Unit tests for driver, db, orm, query, observer, soft_delete, and association components
- Integration test infrastructure
- CI/CD GitHub Actions workflow
- Comprehensive README.md documentation
- Example directories for basic-orm, advanced-queries, models, schema-builder, migrations, configuration, transactions, observers, associations, and soft-deletes
- Documentation files for driver-registration, query-builder, schema-builder, observers, associations, soft-deletes, transactions, and migrations
- Performance benchmarks for CRUD operations and query building

### Changed
- Updated all imports from eloquent to neat package
- Updated schema builder to use neat package structure
- Added schema field to Database struct
- Added Schema() method to Database entry point

### Fixed
- Fixed lint warnings in ToSql tests by using context.TODO() instead of nil
- Fixed import and type mismatches in schema integration
- Added missing dependency for github.com/spf13/cast

### Known Issues
- Schema builder requires config adapter to convert db.DBConfig to config.Config (deferred implementation)
- Full integration testing requires database connections to be set up

## [0.1.0] - Initial Release

### Added
- Initial project structure
- Database abstraction layer
- ORM abstraction layer
- Query builder
- Driver support for MySQL, PostgreSQL, SQLite, SQL Server, Turso
- Connection pooling
- Context support
- Configuration management
- Error handling
- Support utilities

## Bug Fixes

### Transaction query builder no longer leaks statement state (2026-10-25)

**Impact**: Previously, the `tx` query handed to a `Transaction` callback was a
single mutable builder reused for every statement. `WHERE`, `ORDER BY`,
`LIMIT`, joins and other statement-level clauses accumulated across
statements, so e.g. a second `tx.Table(t).Where(id=B).Get()` silently ran
`WHERE id=A AND id=B` and matched nothing.

**Fix**: Terminal operations (`Get`, `First`, `Find`, `Create`, `InsertGetId`,
`Update`, `Delete`, `Save`, `SoftDelete`, `ForceDelete`, `RestoreSoftDeleted`,
`Exec`, `Scan`, `Count`, `Sum`, `Avg`, `Min`, `Max`, `Exists`, `Pluck`,
`Value`, `Chunk`, `Cursor`, `Paginate`, `Load`, `LoadMissing`, `Increment`,
`Decrement`, `UpdateOrCreate`, `UpdateOrInsert`, `FirstOrCreate`,
`FirstOrNew`) now reset statement-level builder state on the query when it is
transaction-bound. `table`/`model` are preserved; transaction plumbing,
scopes, observers and debug state are untouched.

**Compatibility**: Only affects queries inside `Transaction`/`Begin`
callbacks. Non-transactional queries keep the existing mutable-builder
semantics. Code that accidentally relied on WHERE accumulation inside
transactions was already broken.
