# Neat ORM

[![Tests Status](https://github.com/dracory/neat/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/dracory/neat/actions/workflows/tests.yml)
[![golangci-lint](https://golangci-lint.run/badge.svg)](https://golangci-lint.run)
[![PkgGoDev](https://pkg.go.dev/badge/github.com/dracory/neat)](https://pkg.go.dev/github.com/dracory/neat)
[![codecov](https://codecov.io/gh/dracory/neat/branch/main/graph/badge.svg)](https://codecov.io/gh/dracory/neat)

A powerful and elegant ORM (Object-Relational Mapping) library for Go, designed to provide a clean and intuitive interface for database operations. Neat aims to feature parity with Laravel's Eloquent ORM while being built from scratch without GORM dependencies.

## Features

- **Query Builder**: Fluent and intuitive query building interface
- **Query Caching**: TTL-backed query result caching with pluggable backends, automatic table invalidation, and tag-based bulk invalidation
- **ORM**: Full ORM support with models and relationships
- **Validation**: Built-in model validation with struct tags, validation groups, custom rules, and localized error messages
- **Schema Builder**: Database schema creation and modification
- **Migrations**: Complete database migration system with the `Migrator` package, schema builder, rollback support, and automatic tracking (major advantage over most Go ORMs)
- **Seeders**: Database seeding for test and initial data
- **Factories**: Test data generation with factory pattern
- **Snapshot Testing**: Golden-file assertions for query results and migration schemas with CI-safe read-only behavior
- **Multiple Database Support**: MySQL, PostgreSQL, SQLite, SQL Server, Turso, Oracle, Azure Table Storage, CSVDB, JSONDB, XMLDB, GODB
- **Transactions**: Robust transaction support
- **Observers**: Model lifecycle event system
- **Soft Deletes**: Soft delete functionality with multiple strategies (NULL-based and max-date sentinel)
- **Associations**: BelongsTo, HasMany, HasOne, ManyToMany, PolymorphicBelongsTo, PolymorphicHasMany relationships with eager and lazy loading
- **Views**: Create, drop, and introspect database views via `CreateView`, `CreateViewRaw`, `DropView`, `DropViewIfExists`, `HasView` across all supported drivers
- **Array-Backed Sources**: Query in-memory slices of structs or `[]map[string]any` as if they were database tables using `NewArraySourceFrom` — zero boilerplate, no custom `ArraySource` struct required
- **CSVDB Driver**: Query a directory of CSV files on local disk (or an embedded `embed.FS` filesystem compiled into the Go binary) as if they were database tables — each `.csv` file becomes a table, with automatic type inference, BOM stripping, and bulk loading
- **JSONDB Driver**: Query a directory of JSON/JSONL/NDJSON files on local disk (or an embedded `embed.FS` filesystem compiled into the Go binary) as if they were database tables — each file becomes a table, with automatic type inference and bulk loading
- **XMLDB Driver**: Query a directory of XML files on local disk (or an embedded `embed.FS` filesystem compiled into the Go binary) as if they were database tables — each `.xml` file becomes a table, with attributes and leaf elements mapped to columns, automatic type inference, and bulk loading
- **GODB Driver**: Query compiled-in Go data slices as if they were database tables — pass `[]Struct` or `[]map[string]any` via config; no file I/O, no parsing, types come from the Go compiler
- **Azure Table Storage Driver**: Query Microsoft Azure Table Storage and Azure Cosmos DB for Table via `aztables` driver and `aztablessql` SQL translation
- **Connection Pooling**: Efficient connection management
- **Context Support**: Full context.Context support throughout
- **Query Method Aliases**: Sequelize-style (FindAll, FindOne, Destroy) and Django-style (Filter, Exclude, All)
- **Sugar Methods**: Convenience methods (`CountAsVar`, `FirstAsVar`, etc.) that return values directly for improved usability
- **ToSql Interface**: SQL generation without execution
- **Dotted Column References**: `table.column` syntax supported in `OrderBy`, `OrderByDesc`, `Group`, `Distinct`, and `WhereColumn`
- **Security Hardening**: SQL injection prevention with identifier validation

## Key Advantage: Complete Migration System

> **🚀 Most Go ORMs lack comprehensive schema migration support.** Neat ORM includes a complete migration system with the `Migrator` package, schema builder, rollback support, and automatic tracking - something most competitors either lack entirely or require third-party tools for.

## Installation

```bash
go get github.com/dracory/neat
```

## Documentation

- **[HTML Documentation](https://html-preview.github.io/?url=https://github.com/dracory/neat/blob/main/docs/index.html)** - Browse documentation in your browser
- **[Examples](./examples)** - Practical examples for various features

## Quick Start

```go
package main

import (
    "context"
    "log"
    
    "github.com/dracory/neat"
)

type User struct {
    ID    uint
    Name  string
    Email string
}

func main() {
    // Create database connection
    db, err := neat.NewFromDSN("mysql://user:password@localhost:3306/mydb")
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close()
    
    // Query users
    var users []User
    err = db.Query().Where("name", "John").Get(&users)
    if err != nil {
        log.Fatal(err)
    }
    
    log.Printf("Found %d users", len(users))
}
```

## Configuration

### Using DSN String

```go
db, err := neat.NewFromDSN("mysql://user:password@localhost:3306/mydb")
```

### Using DBConfig

```go
config := neat.DBConfig{
    Default: "default",
    Connections: map[string]neat.ConnectionConfig{
        "default": {
            Driver:   "mysql",
            Host:     "localhost",
            Port:     3306,
            Database: "mydb",
            Username: "user",
            Password: "password",
        },
    },
}

db, err := neat.New(config)
```

### Supported DSN Formats

- **MySQL**: `mysql://user:password@localhost:3306/database`
- **PostgreSQL**: `postgres://user:password@localhost:5432/database?sslmode=disable`
- **SQLite**: `sqlite:///path/to/database.db`
- **SQL Server**: `sqlserver://user:password@localhost:1433?database=database`

## ORM Usage

### Models

Neat maps Go structs to database tables using struct tags. For detailed information on table names, column names, and tag priority, see [Models Documentation](./docs/models.html).

### Model Validation

```go
type User struct {
    ID    uint
    Name  string `validate:"required,min=3,max=50"`
    Email string `validate:"required,email"`
    Age   int    `validate:"min=18,max=120"`
}

user := User{Name: "John", Email: "invalid", Age: 30}
if err := db.Query().Model(&user).Validate(); err != nil {
    // err is validation.Errors with user-friendly field messages
}
```

See [Validation Documentation](./docs/validation.html) for validation groups, custom rules, localization, and structured errors.

### Creating Records

```go
user := User{
    Name:  "John Doe",
    Email: "john@example.com",
}
err := db.Query().Create(&user)
```

### Querying Records

```go
var user User
err := db.Query().Where("id", 1).First(&user)

var users []User
err := db.Query().Where("name", "John").Get(&users)
```

### Query Caching

```go
// Cache a query for five minutes
var user User
err := db.Query().Cache(5*time.Minute).Where("id", 1).First(&user)

// Use a custom key and invalidate it explicitly
err = db.Query().Cache("user:1", 10*time.Minute).Where("id", 1).First(&user)
err = db.Query().CacheInvalidate("user:1")

// Attach tags for bulk invalidation
var users []User
err = db.Query().Cache(time.Minute).CacheTags("users").Find(&users)
err = db.Query().CacheInvalidateTags("users")
```

Cached reads use a bounded in-memory backend by default. Successful model writes automatically invalidate entries tagged for their table; transactional writes invalidate after commit. Cache invalidation uses a stable physical database namespace where one can be inferred, while lookup keys also include credentials and result-affecting connection settings so roles, time zones, and credential rotations cannot serve the wrong representation. Handles passed to `NewFromSQLDB` are isolated by default because their physical identity cannot be inferred reliably; `database.WithQueryCacheDSN` supplies the original DSN for physical cache identity when it is available, and `database.WithQueryCacheNamespace` supplies the shared logical fallback for opaque handles. Configured read/write replica routing bypasses caching because replication relationships cannot be verified automatically. SQLite and Turso named in-memory databases using `cache=shared` also bypass caching unless an explicit shared namespace is configured, because their cross-handle lifetime cannot be tracked safely. Configure a shared or external backend with `database.WithQueryCache`:

```go
import (
    "github.com/dracory/neat/database"
    "github.com/dracory/neat/database/cache"
)

backend := cache.NewMemory()
db, err := neat.NewFromDSN(
    "sqlite://app.db",
    database.WithQueryCache(backend, time.Minute),
)
```

A Redis backend is included for shared caches:

```go
import (
    "github.com/redis/go-redis/v9"

    "github.com/dracory/neat/database/cache"
)

client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
backend := cache.NewRedis(client)
```

Other cache stores can be integrated by implementing `database/cache.Backend`, including its atomic generation-checked publication contract. The built-in memory backend reclaims expired entries with timers and evicts least-recently-used entries at its bound; the Redis backend stores each payload and its tag identity in one Redis key, uses expiry-aware tag memberships, and prunes expired or empty tag records during cache activity. Publications are conditional on table/tag generations captured before the database read, preventing a concurrent write invalidation from being overwritten by a stale snapshot.

For replay correctness, caching is skipped when the supplied slice, map, struct, or interface destination already contains caller-supplied state. Use a fresh zero-value destination for cacheable reads. Queries with eager-loaded relations, relation counts/existence, subqueries, unions, or untracked join tables are not cached.

### Updating Records

```go
err := db.Query().Where("id", 1).Update("name", "Jane")
```

### Deleting Records

```go
result, err := db.Query().Where("id", 1).Delete()
```

### Transactions

```go
err := db.Transaction(func(tx neat.Query) error {
    err := tx.Create(&user1)
    if err != nil {
        return err
    }
    
    err = tx.Create(&user2)
    if err != nil {
        return err
    }
    
    return nil
})
```

## Schema Builder

```go
err := db.Schema().Create("users", func(table neat.Blueprint) {
    table.ID()
    table.String("name")
    table.String("email").Unique()
    table.Timestamps()
})
```

### Views

```go
// Create a view from a query builder
err := db.Schema().CreateView("active_users", db.Query().Table("users").Where("active", true))

// Create a view from raw SQL
err := db.Schema().CreateViewRaw("user_summary", "SELECT user_id, COUNT(*) FROM orders GROUP BY user_id")

// Check existence
exists := db.Schema().HasView("active_users")

// Drop (with if-exists guard)
err := db.Schema().DropViewIfExists("active_users")
```

See [Views Documentation](./docs/views.html) for per-driver notes.

## Observers

```go
type UserObserver struct{}

func (o *UserObserver) Creating(event neat.Event) error {
    log.Println("Creating user")
    return nil
}

func (o *UserObserver) Created(event neat.Event) error {
    log.Println("User created")
    return nil
}

// Register observer
db.Orm().Observe([]neat.ModelToObserver{
    {Model: User{}, Observer: UserObserver{}},
})
```

## Soft Deletes

```go
type User struct {
    neat.SoftDeletes
    ID   uint
    Name string
}

// Soft delete
db.Query().Where("id", 1).Delete()

// Include soft-deleted records
db.Query().WithTrashed().Where("id", 1).First(&user)

// Only soft-deleted records
db.Query().OnlyTrashed().Where("id", 1).First(&user)

// Restore soft-deleted record
db.Query().Restore(&user)

// Force delete (permanent)
db.Query().ForceDelete(&user)
```

## Associations

```go
type Post struct {
    ID     uint
    Title  string
    UserID uint
}

type User struct {
    ID    uint
    Name  string
    Posts []Post
}

// Eager loading
db.Query().With("Posts").Where("id", 1).First(&user)

// Lazy loading
db.Query().Load(&user, "Posts")

// Association operations
db.Query().Model(&user).Association("Posts").Append(&post)
```

Many-to-many associations use a pivot table declared on the slice field:

```go
type Role struct {
    ID   uint   `db:"id"`
    Name string `db:"name"`
}

type User struct {
    ID    uint   `db:"id"`
    Name  string `db:"name"`
    Roles []Role `db:"-" neat:"many_to_many:user_roles"`
}

roles := db.Query().Model(&user).Association("Roles")
err := roles.Attach(roleID)
err = roles.Sync([]uint{roleID1, roleID2})
err = roles.Detach(roleID)

var users []User
err = db.Query().Model(&User{}).With("Roles").Find(&users)
```

## Array-Backed Sources

Query in-memory slices as if they were database tables — useful for static data (statuses, countries), mocking in tests, or querying computed datasets.

```go
type Status struct {
    ID    int    `db:"id"`
    Name  string `db:"name"`
    Color string `db:"color"`
}

statuses := []Status{
    {ID: 1, Name: "Pending", Color: "yellow"},
    {ID: 2, Name: "Active",  Color: "green"},
    {ID: 3, Name: "Inactive", Color: "red"},
}

var results []Status
err := db.Query().
    Model(neat.NewArraySourceFrom(statuses)).
    Where("name = ?", "Active").
    OrderBy("id", "asc").
    Get(&results)
```

`NewArraySourceFrom` accepts a slice of structs or `[]map[string]any`. The table name is auto-generated and the schema is inferred from the data. See [Array Source Documentation](./docs/array-source.html) and the [array driver examples](./examples/array-driver).

## CSVDB Driver

Query a directory of CSV files as if they were database tables — supporting both **separate disk directories** and **embedded binary filesystems (`embed.FS`)**. The directory is the database; each `.csv` file is a table; the filename (without `.csv`) is the table name.

```go
// Use Case 1: Separate directory on local disk
configDisk := neat.DBConfig{
    Default: "csv_db",
    Connections: map[string]neat.ConnectionConfig{
        "csv_db": {
            Driver:   "csvdb",
            Database: "/path/to/csv/dir",   // local disk directory path
        },
    },
}

// Use Case 2: Embedded directory compiled into Go binary
//go:embed data/*.csv
var csvFS embed.FS

configEmbedded := neat.DBConfig{
    Default: "csv_db",
    Connections: map[string]neat.ConnectionConfig{
        "csv_db": {
            Driver:   "csvdb",
            Database: "data",               // relative path inside csvFS
            FS:       csvFS,
        },
    },
}

db, _ := neat.New(configDisk)
defer db.Close()

// data/users.csv → "users" table
var users []User
err := db.Query().Model(&User{}).Where("active = ?", true).Get(&users)
```

Column types are inferred from the CSV data (INTEGER, REAL, DATETIME, TEXT). The CSV header row defines column names. All tables are loaded into an in-memory SQLite database engine at connection open time, so the full query builder works: WHERE, JOIN, ORDER BY, aggregates, etc. See the [csvdb-driver example](./examples/csvdb-driver) and the [proposal](./dev/proposals/completed/csv-directory-driver.md).

## JSONDB Driver

Query a directory of JSON, JSONL, or NDJSON files as if they were database tables — supporting both **separate disk directories** and **embedded binary filesystems (`embed.FS`)**. The directory is the database; each `.json`, `.jsonl`, or `.ndjson` file is a table; the filename (without extension) is the table name.

```go
// Use Case 1: Separate directory on local disk
config := neat.DBConfig{
    Default: "json_db",
    Connections: map[string]neat.ConnectionConfig{
        "json_db": {
            Driver:   "jsondb",
            Database: "/path/to/json/dir",   // local disk directory path
        },
    },
}

// Use Case 2: Embedded directory in Go binary (pass ConnectionConfig.FS field)

db, _ := neat.New(config)
defer db.Close()

// data/users.json → "users" table
var users []User
err := db.Query().Model(&User{}).Where("active = ?", true).Get(&users)
```

Object keys across rows define the column schema, with type inference and widening done automatically. All tables are loaded into an in-memory SQLite database engine at connection open time, so the full query builder works: WHERE, JOIN, ORDER BY, aggregates, etc. See the [jsondb-driver example](./examples/jsondb-driver) and the [proposal](./dev/proposals/completed/json-directory-driver.md).

## XMLDB Driver

Query a directory of XML files as if they were database tables — supporting both **separate disk directories** and **embedded binary filesystems (`embed.FS`)**. The directory is the database; each `.xml` file is a table; the filename (without extension) is the table name.

```go
// Use Case 1: Separate directory on local disk
config := neat.DBConfig{
    Default: "xml_db",
    Connections: map[string]neat.ConnectionConfig{
        "xml_db": {
            Driver:   "xmldb",
            Database: "/path/to/xml/dir",   // local disk directory path
        },
    },
}

// Use Case 2: Embedded directory in Go binary (pass ConnectionConfig.FS field)

db, _ := neat.New(config)
defer db.Close()

// data/users.xml → "users" table
var users []User
err := db.Query().Model(&User{}).Where("active = ?", true).Get(&users)
```

Attributes and leaf sub-elements across rows define the column schema, with type inference and widening done automatically. All tables are loaded into an in-memory SQLite database at connection open time, so the full query builder works: WHERE, JOIN, ORDER BY, aggregates, etc. See the [xmldb-driver example](./examples/xmldb-driver) and the [proposal](./dev/proposals/completed/xml-directory-driver.md).

## GODB Driver

Query compiled-in Go data slices as if they were database tables — useful for reference/lookup data, configuration constants, test fixtures, and enum metadata. The data is already in the Go binary (compiled at build time), already typed, and already in memory. No file I/O, no parsing, no type inference ambiguity.

```go
// pkg/blogs/blogs.go — normal Go source, compiled into the binary
var Blogs = []Blog{
    {ID: 1, Title: "Hello World", CategoryID: 1},
    {ID: 2, Title: "Go Tips", CategoryID: 2},
}
```

```go
config := neat.DBConfig{
    Default: "go_db",
    Connections: map[string]neat.ConnectionConfig{
        "go_db": {
            Driver: "godb",
            Tables: driver.Tables{
                "blogs":      blogs.Blogs,
                "categories": blogs.Categories,
            },
        },
    },
}

db, _ := neat.New(config)
defer db.Close()

// Query blogs — works like any other database
var blogs []Blog
db.Query().Model(&Blog{}).Where("category_id = ?", 2).Get(&blogs)

// JOIN across tables — both are in one SQLite DB
var results []BlogWithCategory
db.Query().
    Table("blogs").
    LeftJoin("categories", "blogs.category_id = categories.id").
    Select("blogs.id", "blogs.title", "categories.name AS category_name").
    Get(&results)
```

Struct slices are converted to rows using the same logic as `NewArraySourceFrom` (tag priority `db` > `neat` > `gorm` > snake_case, embedded structs flattened, association fields skipped). Go types map directly to SQLite types — `int`→INTEGER, `float64`→REAL, `bool`→INTEGER, `time.Time`→DATETIME, `[]byte`→BLOB, `string`→TEXT. An alternative `[]godb.Table` slice config style preserves table declaration order. See the [godb-driver example](./examples/godb-driver) and the [proposal](./dev/proposals/completed/go-directory-driver.md).

## Azure Table Storage Driver

Query Microsoft Azure Table Storage and Azure Cosmos DB for Table using Neat ORM's query builder. Azure Table Storage is accessed via the `aztables` driver (powered by `aztablessql`), which translates a supported subset of SQL into REST/OData requests.

```go
config := neat.DBConfig{
    Default: "azure_tables",
    Connections: map[string]neat.ConnectionConfig{
        "azure_tables": {
            Driver: "aztables",
            Dsn:    "DefaultEndpointsProtocol=https;AccountName=myaccount;AccountKey=mykey;TableEndpoint=https://myaccount.table.core.windows.net/;",
        },
    },
}

db, _ := neat.New(config)
defer db.Close()

type Product struct {
    PartitionKey string `db:"PartitionKey"`
    RowKey       string `db:"RowKey"`
    Name         string `db:"Name"`
    Price        float64 `db:"Price"`
}

var products []Product
err := db.Query().Model(&Product{}).Where("Price > ?", 50.0).Get(&products)
```

Entities in Azure Table Storage require `PartitionKey` and `RowKey` string columns. The driver supports standard SQL CRUD operations, `WHERE` filtering with `AND`, column projections, and `LIMIT`. See the [Azure Table Storage Documentation](./docs/databases/aztables.html).

## Supported Databases

- MySQL 5.7+
- PostgreSQL 12+
- SQLite 3+
- SQL Server 2017+
- Turso (SQLite edge)
- Oracle
- Azure Table Storage (NoSQL entity store via `aztablessql`)
- CSVDB (CSV directory as database)
- JSONDB (JSON/JSONL/NDJSON directory as database)
- XMLDB (XML directory as database)
- GODB (compiled-in Go data slices as database)

### Driver Compatibility Matrix

| Feature | SQLite | MySQL | PostgreSQL | Oracle | Turso | SQL Server | Azure Table Storage | CSVDB | JSONDB | XMLDB | GODB |
|---------|--------|-------|------------|--------|-------|------------|---------------------|-------|--------|-------|------|
| **Basic Operations** |
| Open Connection | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Close Connection | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Ping/Health Check | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| **Transactions** |
| BeginTx with Options | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ❌ (batch API only) | ✅ | ✅ | ✅ | ✅ |
| Savepoints | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ❌ | ✅ | ✅ | ✅ | ✅ |
| Isolation Levels | Limited | Full | Full | Full | Limited | Full | N/A | Limited | Limited | Limited | Limited |
| **Placeholder Style** |
| Placeholder Format | `?` | `?` | `$1, $2` | `:1, :2` | `?` | `@p1, @p2` | `?` | `?` | `?` | `?` | `?` |
| **DSN Support** |
| URL-based DSN | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Query Parameters | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | N/A | N/A | N/A | N/A |
| **Connection Pool** |
| MaxOpenConns | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ (pinned to 1) | ✅ (pinned to 1) | ✅ (pinned to 1) | ✅ (pinned to 1) |
| MaxIdleConns | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ (pinned to 1) | ✅ (pinned to 1) | ✅ (pinned to 1) | ✅ (pinned to 1) |
| QueryTimeout | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| **Optimizations** |
| SQLite PRAGMAs | ✅ | ❌ | ❌ | ❌ | ✅ | ❌ | ❌ | ✅ | ✅ | ✅ | ✅ |
| MySQL Charset | ❌ | ✅ (utf8mb4) | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ |
| PostgreSQL SSL | ❌ | ❌ | ✅ (require) | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ | ❌ |

**Notes:**
- **Turso** is a SQLite edge database, so it shares SQLite's placeholder style and PRAGMA support
- **CSVDB**, **JSONDB**, and **XMLDB** use in-memory SQLite under the hood, so they share SQLite's placeholder style, PRAGMA support, and single-connection constraint. The `Database` field holds a directory path (not a file path or DSN)
- **GODB** uses in-memory SQLite under the hood, so it shares SQLite's placeholder style, PRAGMA support, and single-connection constraint. Data is passed via the `Tables` config field (not the `Database` field) — no file I/O, no parsing
- **Transaction Isolation Levels**: SQLite has limited isolation level support (SERIALIZABLE only), MySQL/PostgreSQL/Oracle/SQL Server support all standard levels
- **Savepoints**: All drivers support savepoints through the standard `database/sql` interface
- **Connection Pool**: All drivers support standard `database/sql` connection pooling parameters

## Connection Pool Configuration

Neat ORM provides sensible defaults for connection pooling, but you can customize these settings based on your application's needs.

### Pool Configuration Options

Pool settings are configured on the `DBConfig.Pool` field using `neat.PoolConfig` (durations use `time.Duration`):

```go
config := neat.DBConfig{
    Default: "default",
    Connections: map[string]neat.ConnectionConfig{
        "default": {
            Driver:   "mysql",
            Host:     "localhost",
            Port:     3306,
            Database: "mydb",
            Username: "user",
            Password: "password",
        },
    },
    Pool: neat.PoolConfig{
        MaxIdleConns:    5,                    // Maximum number of idle connections
        MaxOpenConns:    25,                   // Maximum number of open connections
        ConnMaxLifetime: 3600 * time.Second,   // Connection lifetime (1 hour)
        ConnMaxIdleTime: 300 * time.Second,    // Maximum idle time (5 minutes)
        QueryTimeout:    30 * time.Second,     // Query timeout (default: 30 seconds)
    },
}

db, err := neat.New(config)
```

### SQLite-Specific Configuration

**Why SQLite uses MaxOpen=1:**

SQLite has a fundamental limitation: it allows only one writer at a time. Multiple concurrent write operations will cause "database is locked" errors. To prevent this, Neat automatically enforces `MaxOpenConns=1` and `MaxIdleConns=1` for SQLite connections, regardless of your pool configuration.

**SQLite Pool Defaults:**
- `MaxOpenConns`: 1 (enforced to prevent writer contention)
- `MaxIdleConns`: 1 (enforced to prevent writer contention)
- `QueryTimeout`: 30 seconds
- **PRAGMA Optimizations**: Automatically applied (WAL mode, foreign keys, busy timeout)

**Turso (SQLite Edge):**

Turso is a SQLite edge database that inherits SQLite's single-writer limitation. The same pool constraints apply to Turso connections:
- `MaxOpenConns`: 1 (enforced to prevent writer contention)
- `MaxIdleConns`: 1 (enforced to prevent writer contention)
- `QueryTimeout`: 30 seconds
- **PRAGMA Optimizations**: Automatically applied (WAL mode, foreign keys, busy timeout)

**When to use SQLite/Turso:**
- Development and testing
- Low-traffic applications
- Single-process services
- Embedded applications
- Edge computing scenarios (Turso)

**When to avoid SQLite/Turso:**
- High-concurrency write workloads
- Multi-process services requiring concurrent writes
- Production applications with significant write traffic

### MySQL/PostgreSQL/SQL Server/Oracle Configuration

These databases support true concurrent connections and can handle larger connection pools.

**Production Defaults:**
- `MaxOpenConns`: 25 (adjust based on your database server capacity)
- `MaxIdleConns`: 5 (keeps a small pool of ready connections)
- `ConnMaxLifetime`: 3600 seconds (1 hour)
- `ConnMaxIdleTime`: 300 seconds (5 minutes)
- `QueryTimeout`: 30 seconds

**Development Defaults:**
- `MaxOpenConns`: 10 (lower for local development)
- `MaxIdleConns`: 2 (minimal idle connections)
- `ConnMaxLifetime`: 1800 seconds (30 minutes)
- `ConnMaxIdleTime`: 300 seconds (5 minutes)
- `QueryTimeout`: 30 seconds

### Workload-Specific Recommendations

The examples below show only the `Pool` field of `neat.DBConfig`. Durations use `time.Duration`.

**Read-Heavy Workloads:**
```go
Pool: neat.PoolConfig{
    MaxIdleConns:    10,                  // More idle connections for quick reads
    MaxOpenConns:    50,                  // Higher open connection limit
    ConnMaxLifetime: 7200 * time.Second,  // Longer lifetime (2 hours)
    QueryTimeout:    10 * time.Second,    // Shorter timeout for reads
}
```

**Write-Heavy Workloads:**
```go
Pool: neat.PoolConfig{
    MaxIdleConns:    5,                   // Fewer idle connections
    MaxOpenConns:    20,                  // Moderate open connection limit
    ConnMaxLifetime: 3600 * time.Second,  // Standard lifetime (1 hour)
    QueryTimeout:    60 * time.Second,    // Longer timeout for writes
}
```

**High-Concurrency Applications:**
```go
Pool: neat.PoolConfig{
    MaxIdleConns:    20,                  // Larger idle pool
    MaxOpenConns:    100,                 // High open connection limit
    ConnMaxLifetime: 1800 * time.Second,  // Shorter lifetime (30 minutes)
    ConnMaxIdleTime: 120 * time.Second,   // Shorter idle time (2 minutes)
    QueryTimeout:    30 * time.Second,
}
```

**Low-Traffic Services:**
```go
Pool: neat.PoolConfig{
    MaxIdleConns:    2,                   // Minimal idle connections
    MaxOpenConns:    5,                   // Low open connection limit
    ConnMaxLifetime: 3600 * time.Second,  // Standard lifetime
    QueryTimeout:    30 * time.Second,
}
```

### Monitoring and Tuning

Monitor your connection pool metrics to optimize performance:

- **Pool Hit Rate**: High hit rate indicates good pool utilization
- **Wait Time**: Long wait times suggest increasing `MaxOpenConns`
- **Connection Age**: Frequent reconnections suggest increasing `ConnMaxLifetime`
- **Idle Connections**: Too many idle connections waste resources, reduce `MaxIdleConns`

### Important Notes

- **SQLite Constraints**: SQLite pool settings are automatically overridden to prevent "database is locked" errors
- **Query Timeout**: Default is 30 seconds, adjust based on your query complexity
- **Connection Lifetime**: Set shorter lifetimes for cloud databases with connection limits
- **Pool Size**: Never set `MaxOpenConns` higher than your database server's max connection limit

## API Documentation

For detailed API documentation, see the [docs](./docs) directory.

## Examples

For more examples, see the [examples](./examples) directory.

## License

This project is licensed under the GNU Affero General Public License v3.0 - see the LICENSE file for details.

## Testing

### Running Integration Tests with Docker Compose

The project includes a Docker Compose configuration for running integration tests locally with MySQL and PostgreSQL:

```bash
# Start the database containers
docker-compose up -d

# Run MySQL integration tests
go test -v -tags=integration ./integration_tests/mysql/...

# Run PostgreSQL integration tests
go test -v -tags=integration ./integration_tests/postgres/...

# Stop the containers when done
docker-compose down
```

The Docker Compose setup includes:
- **MySQL 8.0** on port `3306` (user: `root`, password: `root`, database: `test`)
- **PostgreSQL 15** on port `55432` (user: `test`, password: `test`, database: `test`)

### Running Unit Tests

```bash
go test ./...
```

### Snapshot Testing

The `support/assert` package provides golden-file assertions for query results and migration schemas:

```go
import "github.com/dracory/neat/support/assert"

func TestUserQuery(t *testing.T) {
    assert.QuerySnapshot(t, db.Query().Model(&User{}).Where("id = ?", 1))
}

func TestCreateUsersMigration(t *testing.T) {
    migration := &CreateUsersTable{}
    migration.SetSchema(db.Schema())
    assert.SchemaSnapshot(t, migration)
}
```

`QuerySnapshot` captures generated SQL, column labels, and positional result rows so duplicate labels in joined queries are preserved. `SchemaSnapshot` runs `migration.Up()` against its injected schema and captures table, column, index, foreign-key, and view metadata, so use an isolated test database. Snapshots are deterministic JSON files stored in `testdata/snapshots` with collision-resistant names derived from the test.

Create or refresh snapshots locally:

```bash
UPDATE_SNAPSHOTS=true go test ./...
```

Do not set `UPDATE_SNAPSHOTS` in CI; the default read-only behavior makes missing or outdated snapshots fail the test suite. Use deterministic fixtures and explicit `ORDER BY` clauses when row order matters.

### Running All Tests

```bash
go test -v ./...
```

### Generating Coverage Reports

To generate a coverage report locally:

```bash
# Generate coverage profile
go test -coverprofile=coverage.out -covermode=atomic ./...

# View coverage percentage in terminal
go tool cover -func=coverage.out

# Generate HTML coverage report
go tool cover -html=coverage.out -o coverage.html
```

The HTML report can be opened in a browser to see detailed coverage information for each file and function.

## Contributing

Contributions are welcome! Please open an issue or submit a pull request.

## Roadmap

### Current Status

Neat ORM is actively developed with the following features implemented:
- ✅ Query Builder with fluent interface and Sugar Methods
- ✅ ORM with model support
- ✅ Schema Builder for database operations
- ✅ Advanced Migration system (`Migrator` package)
- ✅ Seeder system for data seeding
- ✅ Factory pattern for test data
- ✅ Multiple database support (MySQL, PostgreSQL, SQLite, SQL Server, Turso, Oracle, Azure Table Storage, CSVDB, JSONDB, XMLDB, GODB)
- ✅ Transaction support with savepoints and callbacks
- ✅ Observer system for model events
- ✅ Soft deletes with multiple strategies (NULL and Max-Date)
- ✅ Associations (BelongsTo, HasMany, HasOne, ManyToMany, Polymorphic)
- ✅ View management (CreateView, CreateViewRaw, DropView, DropViewIfExists, HasView)
- ✅ Array-backed sources (NewArraySourceFrom for struct and map slices)
- ✅ CSVDB driver (query CSV directory as database with type inference)
- ✅ JSONDB driver (query JSON/JSONL/NDJSON directory as database with type inference)
- ✅ XMLDB driver (query XML directory as database with type inference)
- ✅ GODB driver (query compiled-in Go data slices as database, no file I/O)
- ✅ Connection pooling
- ✅ Context support
- ✅ Query caching with TTL, pluggable backends, automatic table invalidation, and cache tags

### Planned Features

- [ ] Additional migration drivers (SQL, custom drivers)
- [ ] More relationship types (HasManyThrough)
- [ ] Full-text search support
- [ ] Scopes and global scopes
- [ ] Mutators and accessors
- [ ] Model casting
- [ ] Validation integration
- [ ] Query builder debugging tools
- [ ] Additional database drivers

For detailed implementation plans, see [docs/implementation/gaps.md](./docs/implementation/gaps.md).
