package query

import (
	"database/sql"
	"fmt"
	"reflect"
	"time"
)

// Count returns the number of records matching the query.
func (q *Query) Count(count *int64) error {
	defer q.resetStatement()
	q = q.applyScopes()
	// Validate common conditions (build errors, nil DB, empty table)
	if err := q.validate(); err != nil {
		return err
	}
	if count == nil {
		return fmt.Errorf("destination cannot be nil")
	}
	if err := q.validateAggregate("*"); err != nil {
		return err
	}

	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "COUNT"
	clone.aggregateCol = "*"
	clone.distinct = q.distinct
	clone.distinctCols = q.distinctCols

	// Build SELECT query
	builder := NewBuilder(clone)
	sql, args := builder.BuildSelect()
	if clone.loadCachedResult(sql, args, count) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, sql, args...).Scan(count)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, sql, args...).Scan(count) //nolint:ineffassign
	}

	if err != nil {
		return q.failQuery(sql, args, start, fmt.Errorf("failed to execute COUNT query: %w", err))
	}

	// Log query if enabled
	q.logQuery(sql, args, start)
	clone.storeCachedResult(sql, args, count)

	return nil
}

// Sum returns the sum of the specified column.
func (q *Query) Sum(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	if q.buildError != nil {
		return q.buildError
	}
	if dest == nil {
		return fmt.Errorf("destination cannot be nil")
	}
	if err := q.validateAggregate(column); err != nil {
		return err
	}

	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "SUM"
	clone.aggregateCol = column

	// Build SELECT query
	builder := NewBuilder(clone)
	querySQL, args := builder.BuildSelect()
	if clone.loadCachedResult(querySQL, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, querySQL, args...).Scan(dest) //nolint:ineffassign
	}

	if err != nil {
		if err == sql.ErrNoRows {
			// No rows found - set zero value for destination
			zeroValue(dest)
			clone.storeCachedResult(querySQL, args, dest)
			return nil
		}
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to execute SUM query: %w", err))
	}

	// Log query if enabled
	q.logQuery(querySQL, args, start)
	clone.storeCachedResult(querySQL, args, dest)

	return nil
}

// Avg returns the average of the specified column.
func (q *Query) Avg(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	if q.buildError != nil {
		return q.buildError
	}
	if dest == nil {
		return fmt.Errorf("destination cannot be nil")
	}
	if err := q.validateAggregate(column); err != nil {
		return err
	}

	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "AVG"
	clone.aggregateCol = column

	// Build SELECT query
	builder := NewBuilder(clone)
	querySQL, args := builder.BuildSelect()
	if clone.loadCachedResult(querySQL, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, querySQL, args...).Scan(dest) //nolint:ineffassign
	}

	if err != nil {
		if err == sql.ErrNoRows {
			// No rows found - set zero value for destination
			zeroValue(dest)
			clone.storeCachedResult(querySQL, args, dest)
			return nil
		}
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to execute AVG query: %w", err))
	}

	// Log query if enabled
	q.logQuery(querySQL, args, start)
	clone.storeCachedResult(querySQL, args, dest)

	return nil
}

// Min returns the minimum value of the specified column.
func (q *Query) Min(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	if q.buildError != nil {
		return q.buildError
	}
	if dest == nil {
		return fmt.Errorf("destination cannot be nil")
	}
	if err := q.validateAggregate(column); err != nil {
		return err
	}

	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "MIN"
	clone.aggregateCol = column

	// Build SELECT query
	builder := NewBuilder(clone)
	querySQL, args := builder.BuildSelect()
	if clone.loadCachedResult(querySQL, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	}

	if err != nil {
		if err == sql.ErrNoRows {
			// No rows found - set zero value for destination
			zeroValue(dest)
			clone.storeCachedResult(querySQL, args, dest)
			return nil
		}
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to execute MIN query: %w", err))
	}

	// Log query if enabled
	q.logQuery(querySQL, args, start)
	clone.storeCachedResult(querySQL, args, dest)

	return nil
}

// Max returns the maximum value of the specified column.
func (q *Query) Max(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	if q.buildError != nil {
		return q.buildError
	}
	if dest == nil {
		return fmt.Errorf("destination cannot be nil")
	}
	if err := q.validateAggregate(column); err != nil {
		return err
	}

	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "MAX"
	clone.aggregateCol = column

	// Build SELECT query
	builder := NewBuilder(clone)
	querySQL, args := builder.BuildSelect()
	if clone.loadCachedResult(querySQL, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	}

	if err != nil {
		if err == sql.ErrNoRows {
			// No rows found - set zero value for destination
			zeroValue(dest)
			clone.storeCachedResult(querySQL, args, dest)
			return nil
		}
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to execute MAX query: %w", err))
	}

	// Log query if enabled
	q.logQuery(querySQL, args, start)
	clone.storeCachedResult(querySQL, args, dest)

	return nil
}

// Exists checks if any records match the query.
func (q *Query) Exists(exists *bool) error {
	defer q.resetStatement()
	q = q.applyScopes()
	// Validate common conditions (build errors, nil DB, empty table)
	if err := q.validate(); err != nil {
		return err
	}
	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.aggregate = "COUNT"
	clone.aggregateCol = "1"
	limit := 1
	clone.limit = &limit

	// Build SELECT query
	builder := NewBuilder(clone)
	sql, args := builder.BuildSelect()
	if clone.loadCachedResult(sql, args, exists) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var count int64
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, sql, args...).Scan(&count)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, sql, args...).Scan(&count)
	}

	if err != nil {
		return q.failQuery(sql, args, start, fmt.Errorf("failed to execute EXISTS query: %w", err))
	}

	*exists = count > 0

	// Log query if enabled
	q.logQuery(sql, args, start)
	clone.storeCachedResult(sql, args, exists)

	return nil
}

// Pluck retrieves a single column's values from the query results.
func (q *Query) Pluck(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	// Validate common conditions (build errors, nil DB, empty table)
	if err := q.validate(); err != nil {
		return err
	}
	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.selects = []selectClause{{expr: column}}

	// Build SELECT query
	builder := NewBuilder(clone)
	sql, args := builder.BuildSelect()
	if clone.loadCachedResult(sql, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		rows, err := q.tx.QueryContext(ctx, sql, args...)
		if err != nil {
			return q.failQuery(sql, args, start, fmt.Errorf("failed to execute PLUCK query: %w", err))
		}
		defer func() { _ = rows.Close() }()
		q.logQuery(sql, args, start)

		if err := q.pluckRows(rows, dest); err != nil {
			return q.failQueryResults(sql, args, start, err)
		}
		clone.storeCachedResult(sql, args, dest)
		return nil
	}

	databaseConn, err := q.ReadDB()
	if err != nil {
		return err
	}

	rows, err := databaseConn.QueryContext(ctx, sql, args...)
	if err != nil {
		return q.failQuery(sql, args, start, fmt.Errorf("failed to execute PLUCK query: %w", err))
	}
	defer func() { _ = rows.Close() }()
	q.logQuery(sql, args, start)

	if err := q.pluckRows(rows, dest); err != nil {
		return q.failQueryResults(sql, args, start, err)
	}
	clone.storeCachedResult(sql, args, dest)
	return nil
}

// Value retrieves a single column's value from the first result.
func (q *Query) Value(column string, dest any) error {
	defer q.resetStatement()
	q = q.applyScopes()
	if q.buildError != nil {
		return q.buildError
	}
	// Use a clone to avoid mutating the query state
	clone := q.Clone().(*Query)
	clone.selects = []selectClause{{expr: column}}

	// Set limit to 1
	limit := 1
	clone.limit = &limit

	// Build SELECT query
	builder := NewBuilder(clone)
	querySQL, args := builder.BuildSelect()
	if clone.loadCachedResult(querySQL, args, dest) {
		return nil
	}

	// Execute query
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	var err error
	if q.tx != nil {
		err = q.tx.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	} else {
		databaseConn, readErr := q.ReadDB()
		if readErr != nil {
			return readErr
		}
		err = databaseConn.QueryRowContext(ctx, querySQL, args...).Scan(dest)
	}

	if err != nil {
		if err == sql.ErrNoRows {
			// No rows found is not an error for Value - return zero value
			zeroValue(dest)
			clone.storeCachedResult(querySQL, args, dest)
			return nil
		}
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to execute VALUE query: %w", err))
	}

	// Log query if enabled
	q.logQuery(querySQL, args, start)
	clone.storeCachedResult(querySQL, args, dest)

	return nil
}

// pluckRows scans a single column from database rows into the destination.
func (q *Query) pluckRows(rows *sql.Rows, dest any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer {
		return fmt.Errorf("dest must be a pointer")
	}

	destValue = destValue.Elem()

	// Handle slice destination
	if destValue.Kind() == reflect.Slice {
		elemType := destValue.Type().Elem()
		columns, err := rows.Columns()
		if err != nil {
			return queryResultErrorf("failed to get columns: %w", err)
		}

		for rows.Next() {
			// Create new element
			elemPtr := reflect.New(elemType)
			elem := elemPtr.Elem()

			if elem.Kind() == reflect.Map {
				// Scan into a temporary []any then build the map
				values := make([]any, len(columns))
				ptrs := make([]any, len(columns))
				for i := range values {
					ptrs[i] = &values[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					return queryResultErrorf("failed to scan row: %w", err)
				}
				m := reflect.MakeMap(elemType)
				keyType := elemType.Key()
				valType := elemType.Elem()
				for i, col := range columns {
					val := normalizeScanValue(values[i])
					var valVal reflect.Value
					if val == nil {
						valVal = reflect.Zero(valType)
					} else {
						valVal = reflect.ValueOf(val)
					}
					m.SetMapIndex(reflect.ValueOf(col).Convert(keyType), valVal)
				}
				elem.Set(m)
			} else {
				if err := rows.Scan(elem.Addr().Interface()); err != nil {
					return queryResultErrorf("failed to scan row: %w", err)
				}
			}

			// Append to slice
			destValue.Set(reflect.Append(destValue, elem))
		}

		return wrapQueryResultError(rows.Err())
	}

	return fmt.Errorf("unsupported destination type for PLUCK: %T", dest)
}

// zeroValue sets the value pointed to by dest to its zero value using reflection.
func zeroValue(dest any) {
	v := reflect.ValueOf(dest)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
		v.Set(reflect.Zero(v.Type()))
	}
}

// CountAsVar returns the number of records matching the query as a variable.
// This is a convenience method that wraps Count for improved usability.
func (q *Query) CountAsVar() (int64, error) {
	var count int64
	err := q.Count(&count)
	return count, err
}

// SumAsVar returns the sum of the specified column as a variable.
// This is a convenience method that wraps Sum for improved usability.
func (q *Query) SumAsVar(column string) (float64, error) {
	var result float64
	err := q.Sum(column, &result)
	return result, err
}

// AvgAsVar returns the average of the specified column as a variable.
// This is a convenience method that wraps Avg for improved usability.
func (q *Query) AvgAsVar(column string) (float64, error) {
	var result float64
	err := q.Avg(column, &result)
	return result, err
}

// MinAsVar returns the minimum value of the specified column as a variable.
// This is a convenience method that wraps Min for improved usability.
func (q *Query) MinAsVar(column string) (float64, error) {
	var result float64
	err := q.Min(column, &result)
	return result, err
}

// MaxAsVar returns the maximum value of the specified column as a variable.
// This is a convenience method that wraps Max for improved usability.
func (q *Query) MaxAsVar(column string) (float64, error) {
	var result float64
	err := q.Max(column, &result)
	return result, err
}

// ExistsAsVar checks if any records match the query and returns the result as a variable.
// This is a convenience method that wraps Exists for improved usability.
func (q *Query) ExistsAsVar() (bool, error) {
	var exists bool
	err := q.Exists(&exists)
	return exists, err
}

// PluckAsVar retrieves a single column's values from the query results as a variable.
// This is a convenience method that wraps Pluck for improved usability.
func (q *Query) PluckAsVar(column string) ([]any, error) {
	var result []any
	err := q.Pluck(column, &result)
	return result, err
}

// ValueAsVar retrieves a single column's value from the first result as a variable.
// This is a convenience method that wraps Value for improved usability.
func (q *Query) ValueAsVar(column string) (any, error) {
	var result any
	err := q.Value(column, &result)
	return result, err
}
