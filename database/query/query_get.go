package query

import (
	"fmt"
	"reflect"
	"time"
)

// Get retrieves all records matching the query.
func (q *Query) Get(dest any) error {
	defer q.resetStatement()
	// Resolve the table from the destination when .Model()/.Table() was not called.
	// Positional row containers are execution targets, not models.
	if _, positional := dest.(*positionalRows); !positional {
		q.inferTableFromValue(dest)
	}
	q = q.applyScopes()
	// Check for build errors from query construction
	if q.buildError != nil {
		return q.buildError
	}
	// Use a clone to avoid mutating the original query state
	clone := q.Clone().(*Query)

	// Build SELECT query
	builder := NewBuilder(clone)
	sql, args := builder.BuildSelect()
	if clone.loadCachedResult(sql, args, dest) {
		return nil
	}

	start := time.Now()
	ctx, cancel := q.timeoutContext()
	defer cancel()
	if q.tx != nil {
		rows, err := q.tx.QueryContext(ctx, sql, args...)
		if err != nil {
			return q.failQuery(sql, args, start, fmt.Errorf("failed to execute query: %w", err))
		}
		q.logQuery(sql, args, start)
		if err := q.scanRows(rows, dest); err != nil {
			_ = rows.Close()
			return q.failQueryResults(sql, args, start, err)
		}
		_ = rows.Close()

		// Load relations after rows are closed to avoid SQLite deadlock
		if len(q.withRelations) > 0 {
			destValue := reflect.ValueOf(dest)
			if destValue.Kind() == reflect.Pointer {
				destValue = destValue.Elem()
			}
			q.initializeRelations(destValue)
			if err := q.loadRelations(destValue); err != nil {
				return err
			}
		}

		clone.storeCachedResult(sql, args, dest)
		return nil
	}

	dbConn, err := q.ReadDB()
	if err != nil {
		return err
	}

	rows, err := dbConn.QueryContext(ctx, sql, args...)
	if err != nil {
		return q.failQuery(sql, args, start, fmt.Errorf("failed to execute query: %w", err))
	}
	q.logQuery(sql, args, start)
	if err := q.scanRows(rows, dest); err != nil {
		_ = rows.Close()
		return q.failQueryResults(sql, args, start, err)
	}
	_ = rows.Close()

	// Load relations after rows are closed to avoid SQLite deadlock
	if len(q.withRelations) > 0 {
		destValue := reflect.ValueOf(dest)
		if destValue.Kind() == reflect.Pointer {
			destValue = destValue.Elem()
		}
		q.initializeRelations(destValue)
		if err := q.loadRelations(destValue); err != nil {
			return err
		}
	}

	clone.storeCachedResult(sql, args, dest)
	return nil
}

// All is an alias for Get, providing Django-style syntax.
// Retrieves all records matching the query.
func (q *Query) All(dest any) error {
	return q.Get(dest)
}

// FindAll is an alias for All, providing Sequelize-style syntax.
// Retrieves all records matching the query.
func (q *Query) FindAll(dest any) error {
	return q.All(dest)
}

// GetAsVar retrieves all records matching the query as a variable.
// This is a convenience method that wraps Get for improved usability.
func (q *Query) GetAsVar() ([]any, error) {
	var result []any
	err := q.Get(&result)
	return result, err
}

// GetPositionalRows retrieves all records as positional values alongside the
// result column labels. Unlike GetAsVar, duplicate column labels do not cause
// values to overwrite one another.
func (q *Query) GetPositionalRows() ([]string, [][]any, error) {
	var result positionalRows
	err := q.Get(&result)
	return result.Columns, result.Rows, err
}

// AllAsVar is an alias for GetAsVar, providing Django-style syntax.
// Retrieves all records matching the query as a variable.
func (q *Query) AllAsVar() ([]any, error) {
	return q.GetAsVar()
}

// FindAllAsVar is an alias for GetAsVar, providing Sequelize-style syntax.
// Retrieves all records matching the query as a variable.
func (q *Query) FindAllAsVar() ([]any, error) {
	return q.GetAsVar()
}
