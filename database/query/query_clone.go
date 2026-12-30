package query

import (
	"sync"

	"github.com/dracory/neat/contracts/database"
	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/db"
	"github.com/dracory/neat/database/driver"
)

// Clone returns a new Query with shared connection state but empty query-builder state.
func (q *Query) Clone() orm.Query {
	clone := q.newQuery()
	clone.table = q.table
	clone.tableArgs = append([]any{}, q.tableArgs...)
	clone.tableExplicit = q.tableExplicit
	clone.tableLocked = q.tableLocked
	clone.model = q.model
	clone.modelExplicit = q.modelExplicit
	clone.omitColumns = append([]string{}, q.omitColumns...)
	clone.distinct = q.distinct
	clone.distinctCols = append([]string{}, q.distinctCols...)

	clone.wheres = make([]whereClause, len(q.wheres))
	for i, w := range q.wheres {
		clone.wheres[i] = w
		clone.wheres[i].args = append([]any{}, w.args...)
	}

	clone.selects = make([]selectClause, len(q.selects))
	for i, s := range q.selects {
		clone.selects[i] = s
		clone.selects[i].args = append([]any{}, s.args...)
	}

	clone.joins = make([]joinClause, len(q.joins))
	for i, j := range q.joins {
		clone.joins[i] = j
		clone.joins[i].args = append([]any{}, j.args...)
	}

	clone.havings = make([]havingClause, len(q.havings))
	for i, h := range q.havings {
		clone.havings[i] = h
		clone.havings[i].args = append([]any{}, h.args...)
	}

	clone.groups = append([]string{}, q.groups...)
	clone.orders = append([]orderClause{}, q.orders...)

	if q.limit != nil {
		limit := *q.limit
		clone.limit = &limit
	}
	if q.offset != nil {
		offset := *q.offset
		clone.offset = &offset
	}

	clone.includeSoftDeleted = q.includeSoftDeleted
	clone.onlySoftDeleted = q.onlySoftDeleted
	clone.excludeSoftDeleted = q.excludeSoftDeleted
	clone.queryLog = q.queryLog
	clone.rawSQL = q.rawSQL
	clone.rawArgs = append([]any{}, q.rawArgs...)
	clone.lockForUpdate = q.lockForUpdate
	clone.sharedLock = q.sharedLock
	clone.globalScopes = append([]func(orm.Query) orm.Query{}, q.globalScopes...)
	clone.withoutGlobalScopes = q.withoutGlobalScopes
	if q.disabledScopes != nil {
		clone.disabledScopes = make(map[uintptr]bool)
		for k, v := range q.disabledScopes {
			clone.disabledScopes[k] = v
		}
	}
	clone.scopes = append([]func(orm.Query) orm.Query{}, q.scopes...)
	clone.withRelations = append([]string{}, q.withRelations...)
	if q.relationConstraints != nil {
		clone.relationConstraints = make(map[string]func(orm.Query) orm.Query)
		for k, v := range q.relationConstraints {
			clone.relationConstraints[k] = v
		}
	}
	clone.withCountQueries = append([]countQuery{}, q.withCountQueries...)
	clone.withExistsQueries = append([]existsQuery{}, q.withExistsQueries...)
	clone.buildError = q.buildError
	clone.cacheEnabled = q.cacheEnabled
	clone.cacheKey = q.cacheKey
	clone.cacheTTL = q.cacheTTL
	clone.cacheTags = append([]string{}, q.cacheTags...)

	// Per-query population cache
	if q.populatedTables != nil {
		clone.populatedTables = make(map[string]bool)
		for k, v := range q.populatedTables {
			clone.populatedTables[k] = v
		}
	}

	// Transaction state
	clone.inTransaction = q.inTransaction
	clone.tx = q.tx
	clone.savepointLevel = q.savepointLevel
	clone.savepointName = q.savepointName

	// Observer state
	clone.modelToObserver = append([]orm.ModelToObserver{}, q.modelToObserver...)
	clone.withoutEvents = q.withoutEvents
	clone.dispatcher = q.dispatcher

	// Transaction lifecycle hooks
	clone.beforeCommit = append([]func() error{}, q.beforeCommit...)
	clone.afterCommit = append([]func() error{}, q.afterCommit...)
	clone.beforeRollback = append([]func() error{}, q.beforeRollback...)
	clone.afterRollback = append([]func() error{}, q.afterRollback...)

	// Debug state
	q.debugMu.RLock()
	clone.debugState = q.debugState
	q.debugMu.RUnlock()
	clone.debugMu = sync.RWMutex{}

	return clone
}

// Connection returns a new Query instance scoped to the named connection.
func (q *Query) Connection(name string) orm.Query {
	if name == "" || q.dbConfig == nil {
		return q
	}
	if name == q.connection {
		fresh := q.Clone().(*Query)
		fresh.resetStatement()
		return fresh
	}
	connCfg, ok := q.dbConfig.Connections[name]
	if !ok {
		return q
	}
	drv := newDriverForDialect(connCfg.Driver)
	dsn, err := db.NewConfigBuilder(connCfg).BuildDSN()
	if err != nil {
		if q.log != nil {
			q.log.Errorf("failed to build DSN for connection '%s': %v", name, err)
		}
		return q
	}
	sqlDB, err := drv.Open(dsn)
	if err != nil {
		if q.log != nil {
			q.log.Errorf("failed to open connection '%s': %v", name, err)
		}
		return q
	}
	connectionQuery := NewQuery(q.ctx, sqlDB, drv, name, q.dbConfig, q.log)
	connectionQuery.cacheBackend = q.cacheBackend
	connectionQuery.cacheDefaultTTL = q.cacheDefaultTTL
	connectionQuery.cacheWrites = q.cacheWrites
	if q.cacheConfiguredNamespace != "" {
		connectionQuery.UseConfiguredCacheNamespace(q.cacheConfiguredNamespace)
	}
	stableCacheNamespace := connectionQuery.UseStableCacheNamespace(connCfg, dsn)
	if q.cacheConfiguredNamespace != "" && !stableCacheNamespace && !connectionQuery.UsesMemoryCacheStorage() && connectionQuery.CacheNamespaceOverride() == "" {
		connectionQuery.UseCacheNamespace(q.cacheConfiguredNamespace)
	}
	if len(connCfg.Read) > 0 || len(connCfg.Write) > 0 {
		connectionQuery.DisableQueryCache()
	}
	return connectionQuery
}

// newDriverForDialect returns a Driver for the given dialect name.
func newDriverForDialect(dialect database.Driver) driver.Driver {
	switch dialect {
	case database.DriverMysql:
		return driver.NewMySQL()
	case database.DriverPostgres:
		return driver.NewPostgreSQL()
	case database.DriverSqlserver:
		return driver.NewSQLServer()
	case database.DriverTurso:
		return driver.NewTurso()
	case database.DriverOracle:
		return driver.NewOracle()
	case database.DriverArray:
		return driver.NewArray()
	default:
		return driver.NewSQLite()
	}
}
