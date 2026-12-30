package query

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/contracts/log"
	"github.com/dracory/neat/database/cache"
	"github.com/dracory/neat/database/db"
	"github.com/dracory/neat/database/driver"
	"github.com/dracory/neat/database/observer"
)

// rowsQuerier is implemented by both *sql.DB and *sql.Tx.
type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Query implements the Query interface using native database/sql.
type Query struct {
	ctx        context.Context
	db         *sql.DB // primary (write) connection
	readDB     *sql.DB // optional read-replica connection; nil means use db
	writeDB    *sql.DB // optional explicit write connection; nil means use db
	driver     driver.Driver
	connection string
	dbConfig   *db.DBConfig
	log        log.Log
	queryLog   *[]orm.QueryLog
	enableLog  bool

	// Runtime debug state
	debugMu    sync.RWMutex
	debugState bool

	// Query state
	table         string
	tableArgs     []any
	tableExplicit bool // target was set by .Table()/.Model() for the current statement
	tableLocked   bool // target was set by .Table(); persists across statements
	model         any
	modelExplicit bool // model came from .Model(); inferred models drive capabilities, not SELECT projection
	selects       []selectClause
	wheres        []whereClause
	joins         []joinClause
	groups        []string
	havings       []havingClause
	orders        []orderClause
	limit         *int
	offset        *int
	distinct      bool
	distinctCols  []string
	aggregate     string
	aggregateCol  string

	// Transaction state
	inTransaction  bool
	tx             *sql.Tx
	savepointLevel int
	savepointName  string

	// Observer state
	modelToObserver []orm.ModelToObserver
	withoutEvents   bool
	dispatcher      *observer.Dispatcher

	// Transaction lifecycle hooks
	beforeCommit   []func() error
	afterCommit    []func() error
	beforeRollback []func() error
	afterRollback  []func() error

	// Raw SQL state
	rawSQL  string
	rawArgs []any

	// Lock state
	lockForUpdate bool
	sharedLock    bool

	// Scopes
	globalScopes        []func(orm.Query) orm.Query
	withoutGlobalScopes bool
	disabledScopes      map[uintptr]bool
	scopes              []func(orm.Query) orm.Query

	// Omit columns
	omitColumns []string

	// Soft delete state
	includeSoftDeleted bool
	onlySoftDeleted    bool
	excludeSoftDeleted bool

	// Eager loading state
	withRelations       []string
	relationConstraints map[string]func(orm.Query) orm.Query

	// Count and Exists subqueries
	withCountQueries  []countQuery
	withExistsQueries []existsQuery

	// Validation error
	buildError error

	// Per-query population cache (maps table name to populated status)
	populatedTables map[string]bool

	// Query result cache state
	cacheBackend             cache.Backend
	cacheDefaultTTL          time.Duration
	cacheEnabled             bool
	cacheKey                 string
	cacheTTL                 time.Duration
	cacheTags                []string
	cacheWrites              *cacheWriteTracker
	cacheNamespaceValue      string
	cacheLookupIdentity      string
	cacheNamespaceOverride   string
	cacheConfiguredNamespace string
	cacheDisabled            bool
	cacheSharedMemory        bool
	cacheMemoryStorage       bool
	cacheReplaySafe          bool
	cacheGenerations         map[string]uint64
	cacheGenerationCapture   bool
}

// countQuery represents a count subquery for eager loading.
type countQuery struct {
	relation   string
	column     string
	constraint func(orm.Query) orm.Query
}

// existsQuery represents an exists subquery for eager loading.
type existsQuery struct {
	relation   string
	constraint func(orm.Query) orm.Query
}

// whereClause represents a WHERE clause in a query.
type whereClause struct {
	_type string // "and", "or"
	query string
	args  []any
}

// joinClause represents a JOIN clause in a query.
type joinClause struct {
	_type string // "join", "left join", "right join", "cross join"
	query string
	args  []any
}

// havingClause represents a HAVING clause in a query.
type havingClause struct {
	query string
	args  []any
}

// selectClause represents a SELECT clause in a query.
type selectClause struct {
	expr string
	args []any
}

// RawExpression represents a raw SQL expression that can be used as a value in maps
type RawExpression struct {
	SQL  string
	Args []any
}

// orderClause represents an ORDER BY clause in a query.
type orderClause struct {
	column    string
	direction string // dirAsc, dirDesc
}

// RawExpr creates a new raw SQL expression for use in Create/Update values.
// WARNING: This function injects SQL directly without parameterization. NEVER pass user input to this function.
// The SQL will be injected directly into the query, creating a SQL injection vulnerability if used with untrusted data.
// Example: db.Table("users").Create(map[string]any{"created_at": RawExpr("NOW()")})
// Safe usage: Only use with hardcoded SQL expressions like "NOW()", "CURRENT_TIMESTAMP", etc.
// Dangerous usage: RawExpr(userInput) - DO NOT DO THIS
func RawExpr(sql string, args ...any) RawExpression {
	// Filter out nil arguments to prevent issues
	filteredArgs := make([]any, 0, len(args))
	for _, arg := range args {
		if arg != nil {
			filteredArgs = append(filteredArgs, arg)
		}
	}
	return RawExpression{SQL: sql, Args: filteredArgs}
}
