package query

import (
	"context"
	"database/sql"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/contracts/log"
	"github.com/dracory/neat/database/cache"
	"github.com/dracory/neat/database/db"
	"github.com/dracory/neat/database/driver"
	"github.com/dracory/neat/database/observer"
)

// NewQuery creates a new Query instance.
func NewQuery(ctx context.Context, db *sql.DB, drv driver.Driver, connection string, dbConfig *db.DBConfig, log log.Log) *Query {
	if ctx == nil {
		ctx = context.Background()
	}

	debugState := false
	if dbConfig != nil {
		debugConfigMu.RLock()
		debugState = dbConfig.Debug
		debugConfigMu.RUnlock()
	}

	return &Query{
		ctx:                 ctx,
		db:                  db,
		readDB:              nil,
		writeDB:             nil,
		driver:              drv,
		connection:          connection,
		dbConfig:            dbConfig,
		log:                 log,
		enableLog:           false,
		queryLog:            &[]orm.QueryLog{},
		modelToObserver:     make([]orm.ModelToObserver, 0),
		withoutEvents:       false,
		dispatcher:          observer.NewDispatcher(log),
		debugState:          debugState,
		cacheBackend:        cache.NewMemory(),
		cacheDefaultTTL:     defaultQueryCacheTTL,
		cacheWrites:         newCacheWriteTracker(),
		cacheNamespaceValue: newCacheInstanceNamespace(),
	}
}

// NewQueryWithReplicas creates a Query with separate read and write sql.DB connections.
func NewQueryWithReplicas(ctx context.Context, writeConn, readConn *sql.DB, drv driver.Driver, connection string, dbConfig *db.DBConfig, lg log.Log) *Query {
	q := NewQuery(ctx, writeConn, drv, connection, dbConfig, lg)
	q.readDB = readConn
	q.writeDB = writeConn
	return q
}

// readConn returns the connection to use for read (SELECT) queries.
func (q *Query) readConn() *sql.DB {
	if q.readDB != nil {
		return q.readDB
	}
	return q.db
}

// writeConn returns the connection to use for write (INSERT/UPDATE/DELETE) queries.
func (q *Query) writeConn() *sql.DB {
	if q.writeDB != nil {
		return q.writeDB
	}
	return q.db
}

// isPostgres returns true if the driver dialect is PostgreSQL.
func (q *Query) isPostgres() bool {
	return q.driver != nil && q.driver.Dialect() == "postgres"
}

// isSQLServer returns true if the driver dialect is SQL Server.
func (q *Query) isSQLServer() bool {
	return q.driver != nil && q.driver.Dialect() == "sqlserver"
}

// isMySQL returns true if the driver dialect is MySQL.
func (q *Query) isMySQL() bool {
	return q.driver != nil && q.driver.Dialect() == "mysql"
}

// isSQLite returns true if the driver dialect is SQLite-compatible.
// Turso (libSQL) is a SQLite fork and supports the same SQL syntax for
// JSON functions, PRAGMAs, and LIMIT/OFFSET behavior.
func (q *Query) isSQLite() bool {
	return q.driver != nil && (q.driver.Dialect() == "sqlite" || q.driver.Dialect() == "turso" || q.driver.Dialect() == "array")
}

// isAztables returns true if the driver dialect is Azure Table Storage
// (via the aztablessql database/sql driver). The aztablessql driver
// accepts a small SQL subset: unquoted identifiers, ? placeholders,
// LIMIT (no OFFSET), and AND-joined WHERE on simple column names.
// It does not support quoted identifiers, FOR UPDATE, LOCK IN SHARE MODE,
// JOINs, GROUP BY, OR, or subqueries.
func (q *Query) isAztables() bool {
	return q.driver != nil && q.driver.Dialect() == "aztables"
}

// isOracle returns true if the driver dialect is Oracle.
func (q *Query) isOracle() bool {
	return q.driver != nil && q.driver.Dialect() == "oracle"
}

// timeLocation returns the location time values are normalized to before being
// written or compared. It defaults to UTC.
func (q *Query) timeLocation() *time.Location {
	if q.dbConfig != nil && q.dbConfig.TimeLocation != nil {
		return q.dbConfig.TimeLocation
	}
	return time.UTC
}

// newQuery creates a new Query instance with shared connection state.
func (q *Query) newQuery() *Query {
	newQ := NewQuery(q.ctx, q.db, q.driver, q.connection, q.dbConfig, q.log)
	newQ.readDB = q.readDB
	newQ.writeDB = q.writeDB
	newQ.enableLog = q.enableLog
	newQ.queryLog = q.queryLog
	newQ.withRelations = nil
	newQ.relationConstraints = nil
	newQ.cacheBackend = q.cacheBackend
	newQ.cacheDefaultTTL = q.cacheDefaultTTL
	newQ.cacheWrites = q.cacheWrites
	newQ.cacheNamespaceValue = q.cacheNamespaceValue
	newQ.cacheLookupIdentity = q.cacheLookupIdentity
	newQ.cacheNamespaceOverride = q.cacheNamespaceOverride
	newQ.cacheConfiguredNamespace = q.cacheConfiguredNamespace
	newQ.cacheDisabled = q.cacheDisabled
	newQ.cacheSharedMemory = q.cacheSharedMemory
	newQ.cacheMemoryStorage = q.cacheMemoryStorage
	// Note: buildError is intentionally NOT copied to newQuery()
	// newQuery() creates a fresh query without inheriting build errors
	// Use Clone() to preserve buildError across query copies
	return newQ
}
