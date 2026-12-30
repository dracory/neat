package query

import (
	"database/sql"
	"fmt"
	"reflect"
	"time"
)

// Find retrieves records matching the given conditions.
func (q *Query) Find(dest any, conds ...any) error {
	defer q.resetStatement()
	// Resolve the table from the destination when .Model()/.Table() was not called
	q.inferTableFromValue(dest)
	q = q.applyScopes()
	// Validate common conditions (build errors, nil DB, empty table)
	if err := q.validate(); err != nil {
		return err
	}
	// Use a clone to avoid mutating the original query state
	clone := q.Clone().(*Query)

	// Add conditions to where clause
	applyConditions(clone, conds)

	// Build SELECT query
	builder := NewBuilder(clone)
	sqlStr, args := builder.BuildSelect()
	if clone.loadCachedResult(sqlStr, args, dest) {
		return nil
	}

	start := time.Now()
	ctx, cancel := clone.timeoutContext()
	defer cancel()

	scanAndLoad := func(rows *sql.Rows) error {
		if err := clone.scanRows(rows, dest); err != nil {
			_ = rows.Close()
			return clone.failQueryResults(sqlStr, args, start, err)
		}
		_ = rows.Close()

		// Load relations after rows are closed to avoid SQLite deadlock.
		if len(clone.withRelations) > 0 {
			destValue := reflect.ValueOf(dest)
			if destValue.Kind() == reflect.Pointer {
				destValue = destValue.Elem()
			}
			clone.initializeRelations(destValue)
			if err := clone.loadRelations(destValue); err != nil {
				return err
			}
		}
		clone.storeCachedResult(sqlStr, args, dest)
		return nil
	}

	if clone.tx != nil {
		rows, err := clone.tx.QueryContext(ctx, sqlStr, args...)
		if err != nil {
			return clone.failQuery(sqlStr, args, start, fmt.Errorf("failed to execute query: %w", err))
		}
		clone.logQuery(sqlStr, args, start)
		return scanAndLoad(rows)
	}

	dbConn, err := clone.ReadDB()
	if err != nil {
		return err
	}

	rows, err := dbConn.QueryContext(ctx, sqlStr, args...)
	if err != nil {
		return clone.failQuery(sqlStr, args, start, fmt.Errorf("failed to execute query: %w", err))
	}
	clone.logQuery(sqlStr, args, start)
	return scanAndLoad(rows)
}

// FindOrFail retrieves records matching the given conditions or returns an error if not found.
func (q *Query) FindOrFail(dest any, conds ...any) error {
	if err := q.Find(dest, conds...); err != nil {
		return err
	}
	// For slice destinations, empty result is a failure
	v := reflect.Indirect(reflect.ValueOf(dest))
	if v.Kind() == reflect.Slice && v.Len() == 0 {
		return fmt.Errorf("record not found")
	}
	return nil
}

// FindAsVar retrieves records matching the given conditions as a variable.
// This is a convenience method that wraps Find for improved usability.
func (q *Query) FindAsVar(conds ...any) ([]any, error) {
	var result []any
	err := q.Find(&result, conds...)
	return result, err
}
