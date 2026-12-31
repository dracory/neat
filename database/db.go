package database

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	contractsdb "github.com/dracory/neat/contracts/database"
	"github.com/dracory/neat/contracts/database/orm"
	contractsseeder "github.com/dracory/neat/contracts/database/seeder"
	"github.com/dracory/neat/contracts/log"
	querycache "github.com/dracory/neat/database/cache"
	"github.com/dracory/neat/database/db"
	databaseorm "github.com/dracory/neat/database/orm"
	"github.com/dracory/neat/database/schema"
	databaseseeder "github.com/dracory/neat/database/seeder"
)

// Database is the main entry point for the neat package.
type Database struct {
	ctx         context.Context
	config      *db.DBConfig
	logger      log.Log
	eventBus    *databaseorm.EventBus
	ormInstance orm.Orm
	schema      *schema.Schema
	seeder      *databaseseeder.Runner
}

// Option is a functional option for configuring the Database.
type Option func(*options)

type options struct {
	ctx             context.Context
	logger          log.Log
	eventBus        *databaseorm.EventBus
	pool            *db.PoolConfig
	skipPing        bool
	debug           bool
	driver          contractsdb.Driver
	cacheBackend    querycache.Backend
	cacheDefaultTTL time.Duration
	cacheNamespace  string
	cacheDSN        string
}

// WithContext sets the context for the database.
func WithContext(ctx context.Context) Option {
	return func(o *options) {
		o.ctx = ctx
	}
}

// WithLogger sets the logger for the database.
func WithLogger(logger log.Log) Option {
	return func(o *options) {
		o.logger = logger
	}
}

// WithEventBus sets the event bus for the database.
func WithEventBus(eventBus *databaseorm.EventBus) Option {
	return func(o *options) {
		o.eventBus = eventBus
	}
}

// WithPool sets the connection pool configuration for the database.
func WithPool(pool db.PoolConfig) Option {
	return func(o *options) {
		o.pool = &pool
	}
}

// SkipPing skips the initial database ping during connection.
func SkipPing() Option {
	return func(o *options) {
		o.skipPing = true
	}
}

// WithDebug enables debug mode for the database.
func WithDebug() Option {
	return func(o *options) {
		o.debug = true
	}
}

// WithQueryCache configures the backend used by Query.Cache. The default TTL
// is used by Cache() when no explicit TTL is supplied; zero means no expiry.
func WithQueryCache(backend querycache.Backend, defaultTTL time.Duration) Option {
	return func(o *options) {
		o.cacheBackend = backend
		o.cacheDefaultTTL = defaultTTL
	}
}

// WithQueryCacheNamespace sets the logical database namespace used in cache
// keys when physical identity cannot be inferred. Use the same namespace for
// application instances sharing one physical database and backend; use distinct
// namespaces for distinct databases. This is especially important for
// NewFromSQLDB, where the physical database identity cannot be inferred from
// the handle, and for shared in-memory SQLite databases whose lifetime is
// managed outside Neat.
func WithQueryCacheNamespace(namespace string) Option {
	return func(o *options) {
		o.cacheNamespace = namespace
	}
}

// WithQueryCacheDSN supplies the DSN used to open a wrapped *sql.DB handle.
// Neat uses it only to derive the query-cache database identity; it does not
// open a new connection. It is meaningful for NewFromSQLDB, where the original
// connection string cannot be inspected from the handle.
func WithQueryCacheDSN(dsn string) Option {
	return func(o *options) {
		o.cacheDSN = dsn
	}
}

// WithDriver sets the database driver name for NewFromSQLDB when auto-detection
// is not reliable. Valid values: "mysql", "postgres", "sqlite", "sqlserver",
// "oracle", "turso".
func WithDriver(driverName contractsdb.Driver) Option {
	return func(o *options) {
		o.driver = driverName
	}
}

// New creates a new Database instance from a DBConfig.
// The cfg parameter specifies the database configuration including connections and pool settings.
// The opts parameter allows for functional options like WithContext, WithLogger, WithPool, etc.
//
// Example:
//
//	config := db.DBConfig{
//	    Default: "default",
//	    Connections: map[string]db.ConnectionConfig{
//	        "default": {
//	            Driver: contractsdb.DriverSqlite,
//	            Database: ":memory:",
//	        },
//	    },
//	}
//	db, err := New(config, WithLogger(log.NewNoopLogger()))
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer db.Close()
func New(cfg db.DBConfig, opts ...Option) (*Database, error) {
	// Apply options
	o := &options{
		ctx:      context.Background(),
		logger:   log.NewStdLogger(),
		eventBus: databaseorm.NewEventBus(),
	}
	for _, opt := range opts {
		opt(o)
	}

	// Handle nil context by using background context
	if o.ctx == nil {
		o.ctx = context.Background()
	}

	// Ensure default connection is set
	if cfg.Default == "" && len(cfg.Connections) > 0 {
		for name := range cfg.Connections {
			cfg.Default = name
			break
		}
	}

	// Apply pool configuration from options if provided
	if o.pool != nil {
		cfg.Pool = *o.pool
	}

	// Create database instance
	database := &Database{
		ctx:      o.ctx,
		config:   &cfg,
		logger:   o.logger,
		eventBus: o.eventBus,
		seeder:   databaseseeder.NewRunner(),
	}

	// Initialize ORM
	ormInstance, err := databaseorm.BuildOrm(database.ctx, database.config, database.config.Default, database.logger, func() {
		// Refresh function - for now a no-op
	}, databaseorm.WithSkipPing(o.skipPing), databaseorm.WithQueryCache(o.cacheBackend, o.cacheDefaultTTL), databaseorm.WithQueryCacheNamespace(o.cacheNamespace))
	if err != nil {
		return nil, fmt.Errorf("failed to build ORM: %w", err)
	}
	database.ormInstance = ormInstance

	// Initialize Schema
	s, err := schema.NewSchema(database.config, database.logger, database.ormInstance)
	if err != nil {
		return nil, err
	}
	database.schema = s

	return database, nil
}

// NewFromDSN creates a new Database instance from a DSN string.
// Supported DSN formats:
// - PostgreSQL: postgres://user:pass@localhost:5432/mydb?sslmode=require
// - MySQL: mysql://user:pass@tcp(localhost:3306)/mydb?charset=utf8mb4
// - SQLite: sqlite://path/to/database.db
// - SQLite in-memory: sqlite://:memory:
// - Turso (SQLite edge): turso://lib-name.turso.io
// - SQL Server: sqlserver://user:pass@localhost:1433/mydb
// - Oracle: oracle://user:pass@localhost:1521/mydb
//
// Query parameters supported:
// - PostgreSQL: sslmode (default: require), search_path (default: public), timezone (default: UTC)
// - MySQL: charset, loc
//
// Example:
//
//	db, err := NewFromDSN("postgres://user:pass@localhost:5432/mydb?sslmode=require")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer db.Close()
func NewFromDSN(dsn string, opts ...Option) (*Database, error) {
	// Apply options
	o := &options{
		ctx:      context.Background(),
		logger:   log.NewStdLogger(),
		eventBus: databaseorm.NewEventBus(),
	}
	for _, opt := range opts {
		opt(o)
	}

	// Parse DSN
	_, config, err := parseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to parse DSN %s: %w", redactDSN(dsn), err)
	}

	// Create DBConfig
	poolConfig := db.PoolConfig{
		MaxIdleConns:    5,
		MaxOpenConns:    25,
		ConnMaxLifetime: int(time.Hour.Seconds()),
		ConnMaxIdleTime: int(time.Hour.Seconds()),
		QueryTimeout:    30,
	}
	if o.pool != nil {
		poolConfig = *o.pool
	}

	cfg := db.DBConfig{
		Default: "default",
		Connections: map[string]db.ConnectionConfig{
			"default": config,
		},
		Pool:  poolConfig,
		Debug: o.debug,
	}

	return New(cfg, opts...)
}

// NewFromSQLDB creates a new Database instance from an already-open *sql.DB.
// The driver is auto-detected from db.Driver() via reflection. Use WithDriver
// to override when auto-detection is not reliable.
// The caller retains full ownership of sqlDB — Neat will not close it or alter
// its connection-pool settings.
func NewFromSQLDB(sqlDB *sql.DB, opts ...Option) (*Database, error) {
	if sqlDB == nil {
		return nil, fmt.Errorf("sqlDB cannot be nil")
	}

	o := &options{
		ctx:      context.Background(),
		logger:   log.NewStdLogger(),
		eventBus: databaseorm.NewEventBus(),
	}
	for _, opt := range opts {
		opt(o)
	}
	if o.ctx == nil {
		o.ctx = context.Background()
	}

	if o.driver == "" {
		o.driver = detectDriverName(sqlDB)
	}
	if o.driver == "" {
		return nil, fmt.Errorf("cannot detect database driver from *sql.DB; use WithDriver to set it explicitly")
	}

	const connName = "default"
	databaseName := detectDatabaseName(sqlDB, o.driver)
	connectionConfig := db.ConnectionConfig{Driver: o.driver, Database: databaseName}
	if o.driver == contractsdb.DriverPostgres {
		// A wrapped *sql.DB does not expose the DSN it was opened with. Ask
		// PostgreSQL which schema unqualified DDL will use so schema metadata
		// lookups agree with table creation when the connection carries a
		// non-public search_path.
		connectionConfig.Schema = detectPostgresSchema(sqlDB)
	}
	cfg := db.DBConfig{
		Default: connName,
		Connections: map[string]db.ConnectionConfig{
			connName: connectionConfig,
		},
		Debug: o.debug,
	}
	if o.pool != nil {
		cfg.Pool = *o.pool
	}

	database := &Database{
		ctx:      o.ctx,
		config:   &cfg,
		logger:   o.logger,
		eventBus: o.eventBus,
		seeder:   databaseseeder.NewRunner(),
	}

	ormInstance, err := databaseorm.BuildOrmFromDB(o.ctx, sqlDB, o.driver, connName, &cfg, o.logger, func() {}, databaseorm.WithQueryCache(o.cacheBackend, o.cacheDefaultTTL), databaseorm.WithQueryCacheNamespace(o.cacheNamespace), databaseorm.WithQueryCacheDSN(o.cacheDSN))
	if err != nil {
		return nil, fmt.Errorf("failed to build ORM from *sql.DB: %w", err)
	}
	database.ormInstance = ormInstance

	s, err := schema.NewSchema(database.config, database.logger, database.ormInstance)
	if err != nil {
		return nil, err
	}
	database.schema = s

	return database, nil
}

// detectPostgresSchema returns the first existing schema on the connection's
// search path — the schema PostgreSQL uses for unqualified CREATE TABLE. It
// defaults to public when inspection fails, matching NewFromDSN.
func detectPostgresSchema(sqlDB *sql.DB) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var schemaName string
	if err := sqlDB.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schemaName); err == nil && schemaName != "" {
		return schemaName
	}
	return "public"
}

// detectDriverName returns the Neat driver name for the given *sql.DB by
// inspecting the type name of db.Driver() via reflection.
func detectDriverName(sqlDB *sql.DB) contractsdb.Driver {
	name := reflect.ValueOf(sqlDB.Driver()).Type().String()
	switch {
	case strings.Contains(name, "mysql"), strings.Contains(name, "maria"):
		return contractsdb.DriverMysql
	case strings.Contains(name, "postgres"), strings.Contains(name, "pq"), strings.Contains(name, "pgx"):
		return contractsdb.DriverPostgres
	case strings.Contains(name, "sqlite"):
		return contractsdb.DriverSqlite
	case strings.Contains(name, "libsql"), strings.Contains(name, "turso"):
		return contractsdb.DriverTurso
	case strings.Contains(name, "mssql"), strings.Contains(name, "sqlserver"):
		return contractsdb.DriverSqlserver
	case strings.Contains(name, "oracle"):
		return contractsdb.DriverOracle
	default:
		return ""
	}
}

// detectDatabaseName attempts to determine the current database name from an
// already-open *sql.DB connection. Returns an empty string if detection fails.
func detectDatabaseName(sqlDB *sql.DB, driver contractsdb.Driver) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	switch driver {
	case contractsdb.DriverMysql:
		var dbName string
		if err := sqlDB.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&dbName); err == nil {
			return dbName
		}
	case contractsdb.DriverPostgres:
		var dbName string
		if err := sqlDB.QueryRowContext(ctx, "SELECT current_database()").Scan(&dbName); err == nil {
			return dbName
		}
	case contractsdb.DriverSqlserver:
		var dbName string
		if err := sqlDB.QueryRowContext(ctx, "SELECT DB_NAME()").Scan(&dbName); err == nil {
			return dbName
		}
	case contractsdb.DriverOracle:
		var schemaName string
		if err := sqlDB.QueryRowContext(ctx, "SELECT SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') FROM DUAL").Scan(&schemaName); err == nil {
			return schemaName
		}
	case contractsdb.DriverSqlite, contractsdb.DriverTurso, contractsdb.DriverArray, contractsdb.DriverCSVDB, contractsdb.DriverJSONDB, contractsdb.DriverXMLDB, contractsdb.DriverGODB:
		// SQLite, Turso, Array, CSVDB, JSONDB, XMLDB and GODB do not have a database name concept like server DBs.
		// Return "main" which is the default schema name.
		return "main"
	}
	return ""
}

// redactDSN removes credentials from a DSN string for safe logging/error messages.
func redactDSN(dsn string) string {
	if dsn == "" {
		return dsn
	}
	// Handle URL-style DSNs (e.g., postgres://user:pass@host/db)
	if strings.Contains(dsn, "://") {
		parts := strings.SplitN(dsn, "://", 2)
		if len(parts) == 2 {
			scheme := parts[0]
			rest := parts[1]
			// Remove user:password@ part if present — use the LAST '@' so a
			// password containing '@' does not leak its tail.
			if atIdx := strings.LastIndex(rest, "@"); atIdx != -1 {
				rest = "[REDACTED]@" + rest[atIdx+1:]
			}
			// Redact authToken/auth_token/jwt query parameters
			if qIdx := strings.Index(rest, "?"); qIdx != -1 {
				base := rest[:qIdx]
				query := rest[qIdx+1:]
				query = redactQueryParams(query)
				rest = base + "?" + query
			}
			return scheme + "://" + rest
		}
	}
	// Handle keyword/value DSNs (e.g., libpq "host=x user=y password=z ...")
	if strings.Contains(dsn, "=") {
		if redacted, ok := redactKeywordValueDSN(dsn); ok {
			return redacted
		}
	}
	// Handle driver-native MySQL DSNs: user:pass@tcp(host:port)/db — no scheme.
	// Also covers any other schemeless "userinfo@location" DSN. The boundary
	// is the LAST '@' before the address (matching go-sql-driver's parser),
	// so passwords containing '@' are fully redacted.
	if atIdx := strings.LastIndex(dsn, "@"); atIdx != -1 {
		if cIdx := strings.Index(dsn[:atIdx], ":"); cIdx != -1 {
			return dsn[:cIdx+1] + "[REDACTED]" + dsn[atIdx:]
		}
	}
	return dsn
}

// kvSensitiveValueRe matches password-like key=value pairs in keyword/value
// connection strings (libpq-style). The value is either a single-quoted
// string (backslash escapes allowed) or a run of non-space characters.
var kvSensitiveValueRe = regexp.MustCompile(`(?i)(\b(?:\w*password|passwd|pwd)\s*=\s*)('(?:[^'\\]|\\.)*'|\S+)`)

// redactKeywordValueDSN redacts password-like values in space-separated
// key=value connection strings, e.g.
// "host=h user=u password=secret dbname=d". Returns ok=false when no
// password-like key is present.
func redactKeywordValueDSN(dsn string) (string, bool) {
	if !kvSensitiveValueRe.MatchString(dsn) {
		return dsn, false
	}
	return kvSensitiveValueRe.ReplaceAllString(dsn, "${1}[REDACTED]"), true
}

// redactQueryParams redacts sensitive query parameters in a URL query string
// while preserving other parameters exactly as written. It intentionally does
// not use url.ParseQuery: malformed percent-encoding in one value must not
// disable redaction of credentials in another value.
func redactQueryParams(query string) string {
	sensitiveKeys := map[string]bool{
		"authtoken":     true,
		"auth_token":    true,
		"jwt":           true,
		"password":      true,
		"passwd":        true,
		"pwd":           true,
		"token":         true,
		"access_token":  true,
		"refresh_token": true,
		"api_key":       true,
		"apikey":        true,
		"secret":        true,
	}

	parts := strings.Split(query, "&")
	for i, part := range parts {
		key := part
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			key = part[:eq]
		}
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			// Fail closed: a malformed key cannot be proven non-sensitive.
			return "[REDACTED]"
		}
		if !sensitiveKeys[strings.ToLower(decodedKey)] {
			continue
		}
		if eq := strings.IndexByte(part, '='); eq >= 0 {
			parts[i] = part[:eq+1] + "[REDACTED]"
		} else {
			parts[i] = part + "=[REDACTED]"
		}
	}
	return strings.Join(parts, "&")
}

// parseDSN parses a DSN string and returns the driver and connection config.
func parseDSN(dsn string) (contractsdb.Driver, db.ConnectionConfig, error) {
	if dsn == "" {
		return "", db.ConnectionConfig{}, fmt.Errorf("DSN cannot be empty")
	}
	if len(dsn) > 4096 {
		return "", db.ConnectionConfig{}, fmt.Errorf("DSN exceeds maximum length of 4096 characters")
	}

	// Special handling for sqlite:// which url.Parse might fail on if it contains colons like :memory:
	if strings.HasPrefix(dsn, "sqlite://") {
		rawPath := strings.TrimPrefix(dsn, "sqlite://")
		dbPath := rawPath
		if questionIndex := strings.Index(rawPath, "?"); questionIndex != -1 {
			dbPath = rawPath[:questionIndex]
		}
		return contractsdb.DriverSqlite, db.ConnectionConfig{
			Driver:   contractsdb.DriverSqlite,
			Database: dbPath,
		}, nil
	}

	if strings.HasPrefix(dsn, "turso://") {
		rawPath := strings.TrimPrefix(dsn, "turso://")
		dbPath := rawPath
		return contractsdb.DriverTurso, db.ConnectionConfig{
			Driver:   contractsdb.DriverTurso,
			Database: dbPath,
		}, nil
	}

	// Azure Table Storage connection strings are semicolon-delimited key=value
	// pairs (e.g. "DefaultEndpointsProtocol=https;AccountName=...;AccountKey=...").
	// They have no URL scheme, so url.Parse would misinterpret them. Detect the
	// well-known prefix and pass the connection string through verbatim as DSN.
	if strings.HasPrefix(dsn, "DefaultEndpointsProtocol=") {
		return contractsdb.DriverAztables, db.ConnectionConfig{
			Driver: contractsdb.DriverAztables,
			Dsn:    dsn,
		}, nil
	}

	if strings.HasPrefix(dsn, "libsql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", db.ConnectionConfig{}, fmt.Errorf("invalid libsql DSN %s: %w", redactDSN(dsn), err)
		}
		config := db.ConnectionConfig{
			Driver:   contractsdb.DriverTurso,
			Dsn:      dsn,
			Database: u.Hostname(),
		}
		if authToken := u.Query().Get("authToken"); authToken != "" {
			config.Password = authToken
		}
		return contractsdb.DriverTurso, config, nil
	}

	// Detect driver from scheme
	u, err := url.Parse(dsn)
	if err != nil {
		// Fallback for mysql://user:pass@tcp(host:port)/db
		if strings.HasPrefix(dsn, "mysql://") {
			rawDsn := strings.TrimPrefix(dsn, "mysql://")
			config := db.ConnectionConfig{
				Driver: contractsdb.DriverMysql,
				Dsn:    rawDsn,
			}

			// Extract database name: find last '/' and first '?' after it
			lastSlash := strings.LastIndex(rawDsn, "/")
			if lastSlash != -1 {
				dbName := rawDsn[lastSlash+1:]
				if firstQuestion := strings.Index(dbName, "?"); firstQuestion != -1 {
					dbName = dbName[:firstQuestion]
				}
				config.Database = dbName
			}

			// Try to extract username/password for metadata if possible
			if atIndex := strings.LastIndex(rawDsn, "@"); atIndex != -1 {
				userPass := rawDsn[:atIndex]
				if colonIndex := strings.Index(userPass, ":"); colonIndex != -1 {
					config.Username = userPass[:colonIndex]
					config.Password = userPass[colonIndex+1:]
				} else {
					config.Username = userPass
				}
			}

			return contractsdb.DriverMysql, config, nil
		}
		return "", db.ConnectionConfig{}, fmt.Errorf("invalid DSN %s: %w", redactDSN(dsn), err)
	}

	driver := contractsdb.Driver(u.Scheme)
	config := db.ConnectionConfig{
		Driver:   driver,
		Host:     u.Hostname(),
		Username: u.User.Username(),
	}

	if password, ok := u.User.Password(); ok {
		config.Password = password
	}

	// Parse database name from path
	if u.Path != "" {
		config.Database = strings.TrimPrefix(u.Path, "/")
	} else if u.Host != "" && driver == contractsdb.DriverSqlite {
		config.Database = u.Host
	}

	// Parse port
	if portStr := u.Port(); portStr != "" {
		if port, err := strconv.Atoi(portStr); err == nil {
			config.Port = port
		}
	}

	// Parse query parameters for driver-specific options
	query := u.Query()
	switch driver {
	case contractsdb.DriverPostgres:
		config.SSLMode = query.Get("sslmode")
		if config.SSLMode == "" {
			config.SSLMode = "require"
		}
		config.Schema = query.Get("search_path")
		if config.Schema == "" {
			config.Schema = "public"
		}
		config.Timezone = query.Get("timezone")
		if config.Timezone == "" {
			config.Timezone = "UTC"
		}
	case contractsdb.DriverMysql:
		config.Charset = query.Get("charset")
		config.Loc = query.Get("loc")
	}

	return driver, config, nil
}

// Query returns the ORM query builder for executing database operations.
// The returned query object can be used to perform CRUD operations, aggregations,
// and complex queries with joins, where clauses, and more.
//
// Example:
//
//	query := db.Query()
//	var users []User
//	err := query.Table("users").Where("status", "=", "active").Find(&users)
//	if err != nil {
//	    log.Fatal(err)
//	}
func (d *Database) Query() orm.Query {
	return d.ormInstance.Query()
}

// Schema returns the schema builder for database schema operations.
// The returned schema object can be used to create, alter, and drop tables,
// indexes, and other database schema elements.
//
// Example:
//
//	schema := db.Schema()
//	err := schema.CreateTable("users", func(table *schema.Blueprint) {
//	    table.ID()
//	    table.String("name")
//	    table.Timestamps()
//	})
//	if err != nil {
//	    log.Fatal(err)
//	}
func (d *Database) Schema() *schema.Schema {
	return d.schema
}

// DB returns the underlying database connection.
func (d *Database) DB() (*sql.DB, error) {
	return d.ormInstance.DB()
}

// Close closes the database connection.
//
// When the underlying Orm implements Close() (as the concrete *orm.Orm does),
// this calls Orm.Close() instead of closing *sql.DB directly. Orm.Close()
// invokes Array.Cleanup() for array-driver connections, which removes
// populated/locks sync.Map entries — preventing unbounded memory growth
// in long-running services that create and close Database instances.
// If the Orm does not implement Close(), it falls back to direct *sql.DB close.
func (d *Database) Close() error {
	if closer, ok := d.ormInstance.(interface{ Close() error }); ok {
		return closer.Close()
	}
	sqlDB, err := d.ormInstance.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Connection returns a new Database instance for a different connection.
func (d *Database) Connection(name string) (*Database, error) {
	if name == "" {
		name = d.config.Default
	}

	// Check if connection exists in config
	if _, ok := d.config.Connections[name]; !ok {
		return nil, fmt.Errorf("connection %s not found in configuration", name)
	}

	ormConn := d.ormInstance.Connection(name)
	if ormConn == nil {
		return nil, fmt.Errorf("connection %s not found", name)
	}

	schemaConn := d.schema.Connection(name)
	if schemaConn == nil {
		return nil, fmt.Errorf("schema connection %s not found", name)
	}

	// Type assert from interface to concrete type
	schemaInstance, ok := schemaConn.(*schema.Schema)
	if !ok {
		return nil, fmt.Errorf("failed to convert connection to Schema instance")
	}

	newDB := &Database{
		ctx:         d.ctx,
		config:      d.config,
		logger:      d.logger,
		eventBus:    d.eventBus,
		ormInstance: ormConn,
		schema:      schemaInstance,
		seeder:      databaseseeder.NewRunner(),
	}

	return newDB, nil
}

// Transaction executes a function within a database transaction.
// The txFunc parameter is a callback function that receives a transaction query object.
// If the callback returns an error, the transaction is rolled back. If it returns nil,
// the transaction is committed.
//
// The opts parameter allows specifying transaction isolation level and read-only mode.
// For example: &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: false}
//
// This callback pattern is safer than manual Begin/Commit because it ensures
// transactions are always rolled back on error and never left open.
//
// Example:
//
//	err := db.Transaction(func(tx orm.Query) error {
//	    // Perform database operations
//	    if err := tx.Table("users").Create(map[string]any{"name": "John"}); err != nil {
//	        return err // Transaction will be rolled back
//	    }
//	    return nil // Transaction will be committed
//	})
//
// Savepoints:
//
//	Savepoints are supported through the query interface for nested transactions.
//	Use tx.SavePoint("name") and tx.RollbackTo("name") for partial rollbacks.
//
// Transaction Isolation:
//
//	Use opts to control isolation level:
//	- sql.LevelReadUncommitted: Lowest isolation, allows dirty reads
//	- sql.LevelReadCommitted: Prevents dirty reads
//	- sql.LevelRepeatableRead: Prevents dirty and non-repeatable reads
//	- sql.LevelSerializable: Highest isolation, prevents all anomalies
func (d *Database) Transaction(txFunc func(tx orm.Query) error, opts ...*sql.TxOptions) error {
	return d.ormInstance.Transaction(txFunc, opts...)
}

// DatabaseName returns the name of the current database.
func (d *Database) DatabaseName() string {
	return d.ormInstance.DatabaseName()
}

// Name returns the name of the current connection.
func (d *Database) Name() string {
	return d.ormInstance.Name()
}

// DisableQueryLog disables the capturing of executed queries.
func (d *Database) DisableQueryLog() {
	d.ormInstance.DisableQueryLog()
}

// EnableQueryLog enables the capturing of executed queries.
func (d *Database) EnableQueryLog() {
	d.ormInstance.EnableQueryLog()
}

// FlushQueryLog clears the captured queries from the log.
func (d *Database) FlushQueryLog() {
	d.ormInstance.FlushQueryLog()
}

// GetQueryLog retrieves the captured queries from the log.
func (d *Database) GetQueryLog() []orm.QueryLog {
	return d.ormInstance.GetQueryLog()
}

// EnableDebug enables debug mode at runtime for all queries.
func (d *Database) EnableDebug() {
	d.ormInstance.EnableDebug()
}

// DisableDebug disables debug mode at runtime for all queries.
func (d *Database) DisableDebug() {
	d.ormInstance.DisableDebug()
}

// IsDebug returns true if debug mode is enabled.
func (d *Database) IsDebug() bool {
	return d.ormInstance.IsDebug()
}

// Factory returns the ORM factory for creating test data.
func (d *Database) Factory() orm.Factory {
	return d.ormInstance.Factory()
}

// Observe registers an observer for the given model.
func (d *Database) Observe(model any, observer orm.Observer) {
	d.ormInstance.Observe(model, observer)
}

// Seed runs the specified seeders.
func (d *Database) Seed(seeders []contractsseeder.Seeder) error {
	return d.seeder.Call(seeders)
}

// SeedOnce runs the specified seeders only once.
func (d *Database) SeedOnce(seeders []contractsseeder.Seeder) error {
	return d.seeder.CallOnce(seeders)
}

// Seeder returns a seeder facade for advanced seeder operations.
func (d *Database) Seeder() contractsseeder.Facade {
	return d.seeder
}
