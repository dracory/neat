package query

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/observer"
)

// Increment increments a column's value by a specified amount.
func (q *Query) Increment(column string, amount ...any) (*orm.Result, error) {
	defer q.resetStatement()
	if err := q.validateAggregate(column); err != nil {
		return nil, err
	}

	incAmount := int64(1)
	if len(amount) > 0 {
		switch v := amount[0].(type) {
		case int64:
			incAmount = v
		case int:
			incAmount = int64(v)
		case int32:
			incAmount = int64(v)
		}
	}

	// Use ? placeholder - the builder will replace it with dialect-specific placeholder
	quoted := NewBuilder(q).quoteIdentifier(column)
	updateQuery := fmt.Sprintf("%s = %s + ?", quoted, quoted)
	return q.Update(updateQuery, incAmount)
}

// Decrement decrements a column's value by a specified amount.
func (q *Query) Decrement(column string, amount ...any) (*orm.Result, error) {
	defer q.resetStatement()
	if err := q.validateAggregate(column); err != nil {
		return nil, err
	}

	decAmount := int64(1)
	if len(amount) > 0 {
		switch v := amount[0].(type) {
		case int64:
			decAmount = v
		case int:
			decAmount = int64(v)
		case int32:
			decAmount = int64(v)
		}
	}

	// Use ? placeholder - the builder will replace it with dialect-specific placeholder
	quoted := NewBuilder(q).quoteIdentifier(column)
	updateQuery := fmt.Sprintf("%s = %s - ?", quoted, quoted)
	return q.Update(updateQuery, decAmount)
}

// InRandomOrder orders the query results randomly.
func (q *Query) InRandomOrder() orm.Query {
	var order string
	if q.isMySQL() {
		order = "RAND()"
	} else {
		order = "RANDOM()"
	}
	newQ := q.Clone().(*Query)
	newQ.orders = append(newQ.orders, orderClause{column: order, direction: ""})
	return newQ
}

// LockForUpdate locks the selected rows for update.
func (q *Query) LockForUpdate() orm.Query {
	newQ := q.Clone().(*Query)
	newQ.lockForUpdate = true
	return newQ
}

// SharedLock locks the selected rows with a shared lock.
func (q *Query) SharedLock() orm.Query {
	newQ := q.Clone().(*Query)
	newQ.sharedLock = true
	return newQ
}

// Raw sets a raw SQL query to be executed.
func (q *Query) Raw(sql string, values ...any) orm.Query {
	if q == nil {
		return &Query{}
	}
	// Store raw SQL for later use
	newQ := q.Clone().(*Query)
	newQ.rawSQL = sql
	newQ.rawArgs = values
	return newQ
}

// Exec executes a raw SQL query.
func (q *Query) Exec(sql string, values ...any) (*orm.Result, error) {
	defer q.resetStatement()
	// Strip trailing semicolon for Oracle (ORA-00911 error)
	// Oracle doesn't accept semicolons in prepared statement execution
	if q.driver != nil && q.driver.Dialect() == "oracle" {
		sql = strings.TrimRight(sql, ";")
		sql = strings.TrimSpace(sql)
		// Replace ? placeholders with Oracle-style :1, :2, etc.
		placeholderFunc := q.driver.Placeholder
		placeholderCount := strings.Count(sql, "?")
		replacedSQL := sql
		for i := 0; i < placeholderCount; i++ {
			replacedSQL = strings.Replace(replacedSQL, "?", placeholderFunc(i+1), 1)
		}
		sql = replacedSQL
	}

	// Execute raw SQL
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	var result interface{ RowsAffected() (int64, error) }
	if q.tx != nil {
		result, err = q.tx.ExecContext(ctx, sql, values...)
	} else {
		databaseConn, dbErr := q.DB()
		if dbErr != nil {
			return nil, dbErr
		}
		result, err = databaseConn.ExecContext(ctx, sql, values...)
	}

	if err != nil {
		return nil, q.failQuery(sql, values, start, fmt.Errorf("failed to execute raw SQL: %w", err))
	}
	q.logQuery(sql, values, start)

	if result == nil {
		return &orm.Result{
			RowsAffected: 0,
		}, nil
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return &orm.Result{
			RowsAffected: 0,
		}, nil
	}
	return &orm.Result{
		RowsAffected: rowsAffected,
	}, nil
}

// Omit specifies columns to omit from INSERT/UPDATE operations.
func (q *Query) Omit(columns ...string) orm.Query {
	newQ := q.Clone().(*Query)
	newQ.omitColumns = append(newQ.omitColumns, columns...)
	return newQ
}

// RestoreSoftDeleted restores a soft-deleted record.
func (q *Query) RestoreSoftDeleted(model ...any) (*orm.Result, error) {
	defer q.resetStatement()
	// Resolve the table from a struct-like argument when .Model()/.Table() was not called
	q.inferTableFromConds(model)
	q = q.applyScopes()
	// Fire Restoring event if not disabled
	if !q.withoutEvents && len(model) > 0 {
		attributes := observer.ExtractModelAttributes(model[0])
		if err := q.dispatcher.DispatchRestoring(q.ctx, model[0], q.modelToObserver, nil, attributes, nil, q); err != nil {
			return nil, fmt.Errorf("restoring event error: %w", err)
		}
	}

	// Build UPDATE query to restore soft-deleted record
	// Clone the query to preserve WHERE clauses
	clone := q.Clone().(*Query)
	clone.includeSoftDeleted = true

	// If a model instance is provided, extract its ID and add WHERE clause
	// Clear existing WHERE clauses if model has a non-zero ID to use ID-based restore
	if len(model) > 0 && model[0] != nil {
		v := reflect.ValueOf(model[0])
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		if v.Kind() == reflect.Struct {
			// Try to get ID field
			idField := v.FieldByName("ID")
			if idField.IsValid() && !idField.IsZero() {
				var idValue any
				switch idField.Kind() {
				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					idValue = idField.Int()
				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					idValue = idField.Uint()
				default:
					idValue = idField.Interface()
				}
				// Add WHERE clause if ID is non-zero
				if idValue != nil {
					// Clear existing WHERE clauses and use ID-based WHERE
					clone.wheres = []whereClause{{_type: "and", query: "id = ?", args: []any{idValue}}}
				}
			}
			// If ID is zero, use existing WHERE clauses (caller should provide explicit conditions)
		}
	}

	builder := NewBuilder(clone)
	col := getSoftDeleteColumn(q.model)
	// Check if model implements SoftDeleteStrategy for custom restore value
	var restoreValue any = nil // NULL-based default
	if strat, ok := q.model.(orm.SoftDeleteStrategy); ok {
		restoreValue = strat.RestoreValue()
	}
	sql, args := builder.BuildUpdate(map[string]any{col: restoreValue})
	if sql == "" {
		return nil, fmt.Errorf("failed to build RESTORE query")
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	var err error
	var result interface{ RowsAffected() (int64, error) }
	start := time.Now()
	if q.tx != nil {
		result, err = q.tx.ExecContext(ctx, sql, args...)
	} else {
		dbConn, dbErr := q.DB()
		if dbErr != nil {
			return nil, dbErr
		}
		result, err = dbConn.ExecContext(ctx, sql, args...)
	}

	if err != nil {
		return nil, q.failQuery(sql, args, start, fmt.Errorf("failed to execute RESTORE query: %w", err))
	}
	q.logQuery(sql, args, start)
	q.recordCacheWrite()

	// Fire Restored event if not disabled
	if !q.withoutEvents && len(model) > 0 {
		attributes := observer.ExtractModelAttributes(model[0])
		if err := q.dispatcher.DispatchRestored(q.ctx, model[0], q.modelToObserver, nil, attributes, nil, q); err != nil {
			return nil, fmt.Errorf("restored event error: %w", err)
		}
	}

	// Get affected rows
	var rowsAffected int64
	if result != nil {
		rowsAffected, _ = result.RowsAffected()
	}
	return &orm.Result{
		RowsAffected: rowsAffected,
	}, nil
}

// Restore restores a soft-deleted record.
//
// Deprecated: Use RestoreSoftDeleted() instead.
func (q *Query) Restore(model ...any) (*orm.Result, error) {
	return q.RestoreSoftDeleted(model...)
}

// ForceDelete permanently deletes a record (bypasses soft delete).
//
// Deprecated: Use HardDelete() instead.
func (q *Query) ForceDelete(value ...any) (*orm.Result, error) {
	defer q.resetStatement()
	// Work on a clone to avoid mutating the original query and to apply
	// any variadic value arguments as additional WHERE conditions.
	clone := q.Clone().(*Query)
	if len(value) > 0 {
		applyConditions(clone, value)
		// Resolve the table from a struct-like argument when .Model()/.Table() was not called
		clone.inferTableFromConds(value)
	}
	// Apply scopes after inference so inferred-model global scopes are included
	clone = clone.applyScopes()

	// Fire ForceDeleting event if not disabled
	if !clone.withoutEvents && clone.model != nil {
		attributes := observer.ExtractModelAttributes(clone.model)
		if err := clone.dispatcher.DispatchForceDeleting(clone.ctx, clone.model, clone.modelToObserver, nil, attributes, nil, clone); err != nil {
			return nil, fmt.Errorf("force_deleting event error: %w", err)
		}
	}

	// Build DELETE query (permanent delete, not soft delete)
	// Use includeSoftDeleted to include soft-deleted records
	clone.includeSoftDeleted = true
	builder := NewBuilder(clone)
	sql, args := builder.BuildDelete()
	if sql == "" {
		return nil, fmt.Errorf("failed to build FORCE DELETE query")
	}

	// Execute query
	ctx, cancel := clone.timeoutContext()
	defer cancel()
	var err error
	var result interface{ RowsAffected() (int64, error) }
	start := time.Now()
	if clone.tx != nil {
		result, err = clone.tx.ExecContext(ctx, sql, args...)
	} else {
		dbConn, dbErr := clone.DB()
		if dbErr != nil {
			return nil, dbErr
		}
		result, err = dbConn.ExecContext(ctx, sql, args...)
	}

	if err != nil {
		return nil, clone.failQuery(sql, args, start, fmt.Errorf("failed to execute FORCE DELETE query: %w", err))
	}
	clone.logQuery(sql, args, start)
	clone.recordCacheWrite()

	// Fire ForceDeleted event if not disabled
	if !clone.withoutEvents && clone.model != nil {
		attributes := observer.ExtractModelAttributes(clone.model)
		if err := clone.dispatcher.DispatchForceDeleted(clone.ctx, clone.model, clone.modelToObserver, nil, attributes, nil, clone); err != nil {
			return nil, fmt.Errorf("force_deleted event error: %w", err)
		}
	}

	// Get affected rows
	var rowsAffected int64
	if result != nil {
		rowsAffected, _ = result.RowsAffected()
	}
	return &orm.Result{
		RowsAffected: rowsAffected,
	}, nil
}

// HardDelete permanently deletes a record (bypasses soft delete).
// This is an intuitive alias for ForceDelete().
func (q *Query) HardDelete(value ...any) (*orm.Result, error) {
	return q.ForceDelete(value...)
}
