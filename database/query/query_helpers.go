package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	neaterrors "github.com/dracory/neat/errors"
)

// logQuery appends a QueryLog entry with the actual execution duration.
// It also emits a warning via the logger when SlowThreshold is configured and exceeded.
// It returns the elapsed execution time in milliseconds.
func (q *Query) logQuery(sql string, bindings []any, start time.Time) float64 {
	elapsed := float64(time.Since(start)) / float64(time.Millisecond)
	if q.enableLog && q.queryLog != nil {
		var loggedBindings []any
		if q.IsDebug() {
			loggedBindings = bindings
		}
		*q.queryLog = append(*q.queryLog, orm.QueryLog{
			Query:    sql,
			Bindings: loggedBindings,
			Time:     elapsed,
		})
	}
	// Slow-query warning
	if q.dbConfig != nil && q.dbConfig.SlowThreshold > 0 && elapsed >= float64(q.dbConfig.SlowThreshold) {
		if q.log != nil {
			q.log.Warningf("[slow query %.1fms] %s [%d bindings redacted]", elapsed, q.normalizeQueryShape(sql), len(bindings))
		}
	}
	return elapsed
}

// queryError adds debug-only query context to an execution error. It is only
// constructed when debug mode is enabled, so production error messages never
// expose SQL text, query shape, timing, or stack details.
type queryError struct {
	inner      error
	queryShape string
	durationMs float64
	stackTrace string
}

func (e *queryError) Error() string {
	return fmt.Sprintf("%v\nquery shape: %s\nduration: %.1fms\nstack trace:\n%s", e.inner, e.queryShape, e.durationMs, e.stackTrace)
}

func (e *queryError) Unwrap() error { return e.inner }

// QueryShape returns the normalized SQL shape with literals removed.
func (e *queryError) QueryShape() string { return e.queryShape }

// DurationMs returns the query execution time in milliseconds.
func (e *queryError) DurationMs() float64 { return e.durationMs }

// StackTrace returns the captured query error stack trace.
func (e *queryError) StackTrace() string { return e.stackTrace }

// failQuery records execution timing for a failed query and returns the error
// sanitized for the current debug mode. In debug mode the returned error also
// contains a normalized query shape and stack trace, and the logger receives a
// single failure entry with duration and query shape. Parameter values are
// never included in the normalized shape.
func (q *Query) failQuery(sql string, bindings []any, start time.Time, err error) error {
	return q.failQueryInternal(sql, bindings, start, err, true, 4)
}

// failQueryAfterLog is like failQuery but does not append another query-log
// entry. It is used for row-processing failures after the initial execution
// has already been logged.
func (q *Query) failQueryAfterLog(sql string, bindings []any, start time.Time, err error) error {
	return q.failQueryInternal(sql, bindings, start, err, false, 4)
}

func (q *Query) failQueryAfterLogSkip(sql string, bindings []any, start time.Time, err error, stackSkip int) error {
	return q.failQueryInternal(sql, bindings, start, err, false, stackSkip)
}

func (q *Query) failQueryInternal(sqlText string, bindings []any, start time.Time, err error, recordLog bool, stackSkip int) error {
	if err == nil {
		return nil
	}

	elapsed := float64(time.Since(start)) / float64(time.Millisecond)
	if recordLog {
		elapsed = q.logQuery(sqlText, bindings, start)
	}
	if !q.IsDebug() {
		// failQuery is only used for database query failures, so production
		// redaction does not depend on whether the driver happened to include
		// a SQL-related keyword in its error text.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return &redactedError{inner: err}
	}

	shape := q.normalizeQueryShape(sqlText)
	inner := err
	err = &queryError{
		inner:      inner,
		queryShape: shape,
		durationMs: elapsed,
		stackTrace: captureStackTrace(stackSkip),
	}
	if q.log != nil {
		q.log.Errorf("[failed query %.1fms] %s: %v", elapsed, shape, inner)
	}
	return q.sanitizeErrorInternal(err, false)
}

// queryResultError marks errors produced while reading database rows. These
// errors belong to the query execution path even though they occur after the
// initial QueryContext call has succeeded.
type queryResultError struct {
	inner error
}

func (e *queryResultError) Error() string { return e.inner.Error() }
func (e *queryResultError) Unwrap() error { return e.inner }

func wrapQueryResultError(err error) error {
	if err == nil {
		return nil
	}
	return &queryResultError{inner: err}
}

func queryResultErrorf(format string, args ...any) error {
	return wrapQueryResultError(fmt.Errorf(format, args...))
}

// failQueryResults sanitizes and enriches row-processing failures while
// leaving caller/callback validation errors unchanged. sql.ErrNoRows is also
// preserved because several higher-level APIs use it as a control-flow signal.
func (q *Query) failQueryResults(sqlText string, bindings []any, start time.Time, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var resultErr *queryResultError
	if !errors.As(err, &resultErr) {
		return err
	}
	return q.failQueryAfterLogSkip(sqlText, bindings, start, fmt.Errorf("failed to process query results: %w", err), 5)
}

// normalizeQueryShape returns a compact representation of SQL with whitespace
// collapsed and string, numeric, and dollar-quoted literals replaced by ?.
// Comments are removed. The result is intended for diagnostics where parameter
// values and inline literals must never appear. Without dialect information it
// treats double-quoted text conservatively as a literal.
func normalizeQueryShape(sqlText string) string {
	return normalizeQueryShapeForDialect(sqlText, "")
}

// normalizeQueryShape normalizes SQL using the query's database dialect.
func (q *Query) normalizeQueryShape(sqlText string) string {
	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	return normalizeQueryShapeForDialect(sqlText, dialect)
}

func normalizeQueryShapeForDialect(sqlText, dialect string) string {
	// Double-quoted text is unambiguously an identifier in these dialects.
	// In MySQL and SQLite-family databases it can also be a string literal,
	// so treating it as an identifier there can leak inline values.
	preserveDoubleQuotedIdentifiers := dialect == "postgres" || dialect == "sqlserver" || dialect == "oracle"
	const maxQueryShapeLength = 500

	sqlText = strings.TrimSpace(sqlText)
	if sqlText == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(sqlText))
	pendingSpace := false
	writeByte := func(c byte) {
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteByte(c)
	}

	for i := 0; i < len(sqlText); {
		c := sqlText[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			pendingSpace = true
			i++
			continue
		}

		// Remove line comments.
		if (c == '-' && i+1 < len(sqlText) && sqlText[i+1] == '-') || c == '#' {
			if c == '-' {
				i += 2
			} else {
				i++
			}
			for i < len(sqlText) && sqlText[i] != '\n' {
				i++
			}
			pendingSpace = true
			continue
		}

		// Remove block comments.
		if c == '/' && i+1 < len(sqlText) && sqlText[i+1] == '*' {
			i += 2
			for i+1 < len(sqlText) && (sqlText[i] != '*' || sqlText[i+1] != '/') {
				i++
			}
			if i+1 < len(sqlText) {
				i += 2
			}
			pendingSpace = true
			continue
		}

		// Replace single-quoted string literals. Doubled quotes and
		// backslash escapes are consumed as part of the literal.
		if c == '\'' {
			writeByte('?')
			i++
			for i < len(sqlText) {
				if sqlText[i] == '\\' {
					i += 2
					continue
				}
				if sqlText[i] == '\'' {
					if i+1 < len(sqlText) && sqlText[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}

		// Replace double-quoted text in dialects where it can be a string
		// literal. Doubled quotes and backslash escapes are consumed as part
		// of the literal, including unterminated input.
		if c == '"' && !preserveDoubleQuotedIdentifiers {
			writeByte('?')
			i++
			for i < len(sqlText) {
				if sqlText[i] == '\\' {
					i += 2
					continue
				}
				if sqlText[i] == '"' {
					if i+1 < len(sqlText) && sqlText[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			continue
		}

		// Preserve quoted identifiers so the shape remains useful for debugging
		// in dialects where their quoting is unambiguous. Backticks and brackets
		// are identifier quoting mechanisms in the supported dialects.
		if c == '"' || c == '`' || c == '[' {
			end := c
			if c == '[' {
				end = ']'
			}
			writeByte(c)
			i++
			for i < len(sqlText) {
				current := sqlText[i]
				b.WriteByte(current)
				i++
				if current == end {
					if i < len(sqlText) && sqlText[i] == end {
						b.WriteByte(sqlText[i])
						i++
						continue
					}
					break
				}
			}
			continue
		}

		// Preserve positional placeholders such as $1 and :1.
		if (c == '$' || c == ':') && i+1 < len(sqlText) && isDigitByte(sqlText[i+1]) {
			writeByte(c)
			i++
			for i < len(sqlText) && isDigitByte(sqlText[i]) {
				writeByte(sqlText[i])
				i++
			}
			continue
		}

		// Replace PostgreSQL dollar-quoted strings such as $$value$$ or $tag$value$tag$.
		if c == '$' {
			j := i + 1
			for j < len(sqlText) && isIdentifierByte(sqlText[j]) {
				j++
			}
			if j < len(sqlText) && sqlText[j] == '$' {
				tag := sqlText[i : j+1]
				rest := sqlText[j+1:]
				if end := strings.Index(rest, tag); end >= 0 {
					writeByte('?')
					i = j + 1 + end + len(tag)
					continue
				}
				// An unterminated dollar-quoted string is invalid SQL, but fail
				// closed rather than copying its contents into diagnostics.
				writeByte('?')
				i = len(sqlText)
				continue
			}
		}

		// Replace numeric literals while preserving digits inside identifiers.
		if isDigitByte(c) && (i == 0 || (!isIdentifierByte(sqlText[i-1]) && sqlText[i-1] != '$' && sqlText[i-1] != ':' && sqlText[i-1] != '?' && sqlText[i-1] != '@')) {
			firstDigit := c
			writeByte('?')
			i++

			// Hexadecimal literals such as 0xFF.
			if firstDigit == '0' && i < len(sqlText) && (sqlText[i] == 'x' || sqlText[i] == 'X') {
				i++
				for i < len(sqlText) && isHexDigitByte(sqlText[i]) {
					i++
				}
				continue
			}

			seenDot := false
			for i < len(sqlText) {
				if isDigitByte(sqlText[i]) {
					i++
					continue
				}
				if sqlText[i] == '.' && !seenDot && i+1 < len(sqlText) && isDigitByte(sqlText[i+1]) {
					seenDot = true
					i++
					continue
				}
				if sqlText[i] == 'e' || sqlText[i] == 'E' {
					j := i + 1
					if j < len(sqlText) && (sqlText[j] == '+' || sqlText[j] == '-') {
						j++
					}
					if j < len(sqlText) && isDigitByte(sqlText[j]) {
						i = j + 1
						for i < len(sqlText) && isDigitByte(sqlText[i]) {
							i++
						}
						continue
					}
				}
				break
			}
			continue
		}

		writeByte(c)
		i++
	}

	shape := b.String()
	if runes := []rune(shape); len(runes) > maxQueryShapeLength {
		shape = string(runes[:maxQueryShapeLength]) + "..."
	}
	return shape
}

func isDigitByte(c byte) bool {
	return c >= '0' && c <= '9'
}

func isHexDigitByte(c byte) bool {
	return isDigitByte(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isIdentifierByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// captureStackTrace formats a compact stack trace for query diagnostics.
func captureStackTrace(skip int) string {
	pcs := make([]uintptr, 24)
	n := runtime.Callers(skip, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		frame, more := frames.Next()
		if frame.Function != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			fmt.Fprintf(&b, "%s\n    %s:%d", frame.Function, frame.File, frame.Line)
		}
		if !more {
			break
		}
	}
	if b.Len() == 0 {
		return "unavailable"
	}
	return b.String()
}

// invalidColumnError records a buildError for an invalid column reference
// and returns the query for chaining. Used by chainable methods that cannot
// return an error directly — the error surfaces on the next terminal call.
func (q *Query) invalidColumnError(method, column string) orm.Query {
	if q.buildError == nil {
		q.buildError = fmt.Errorf("invalid column name in %s: %q", method, column)
	}
	return q
}

func (q *Query) validateAggregate(column string) error {
	// Validate column name: alphanumeric, underscores, dots or *
	for _, r := range column {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '.' && r != '*' {
			return fmt.Errorf("invalid column name: %s", column)
		}
	}

	return nil
}

// validate checks for common validation errors before executing terminal methods.
// It validates that the database connection is not nil and that a table name is set.
// This provides clear, structured errors instead of relying on database driver errors.
func (q *Query) validate() error {
	// Check for build errors from query construction
	if q.buildError != nil {
		return q.buildError
	}
	// Check for nil database connection
	if q.db == nil && q.readDB == nil && q.writeDB == nil {
		return neaterrors.ErrNilDatabase.SetModule("query")
	}

	// Check for empty table name (only for operations that require a table)
	if q.table == "" && q.rawSQL == "" {
		return neaterrors.NewValidationError("table name cannot be empty").SetModule("query")
	}

	return nil
}

// timeoutContext returns a context derived from q.ctx with a QueryTimeout deadline
// applied when one is configured. The caller must invoke the returned cancel func
// (e.g. via defer) to release resources.
func (q *Query) timeoutContext() (context.Context, context.CancelFunc) {
	base := q.ctx
	if base == nil {
		base = context.Background()
	}
	if q.dbConfig != nil && q.dbConfig.Pool.QueryTimeout > 0 {
		return context.WithTimeout(base, time.Duration(q.dbConfig.Pool.QueryTimeout)*time.Second)
	}
	return base, func() {}
}

// resetStatement clears statement-level builder state after every terminal
// operation executes, inside and outside transactions. *Query is a mutable
// builder; without a reset, WHERE/ORDER/LIMIT/scope clauses from one
// statement leak into the next when the same query object is reused
// (e.g. `q.Where(a).Get()` followed by `q.Where(b).Get()` would run
// `WHERE a AND b`).
//
// The target context — q.table, q.tableArgs, q.model and the model-derived
// globalScopes — is intentionally kept so multi-terminal idioms like
// `q.Model(m).Where(a).First(&r)` followed by `q.Count(&n)` keep working.
// It is demoted to a weak default, though: tableExplicit is cleared so
// inferTableFromValue() can retarget the next statement when its value
// resolves a different table. A .Model()-derived target therefore can't
// silently hijack an inferred statement (INSERT INTO edges for a node row).
// Only a target set via .Table() is locked against inference — that is a
// deliberate user-chosen context and wins until another .Table()/.Model()
// call changes it.
//
// Transaction plumbing (tx handle, savepoints, hooks), observers,
// and debug state are intentionally preserved — only the per-statement
// SQL-building fields are cleared.
//
// Internal flows that run several statements for one logical operation
// (Save, Paginate, updateOrInsertInTransaction, updateOrCreateInTransaction,
// Load) either work on clones or re-resolve the table from the statement's
// value/dest on each call, so they are unaffected.
func (q *Query) resetStatement() {
	q.tableExplicit = false
	q.withoutGlobalScopes = false
	q.disabledScopes = nil
	q.scopes = nil
	q.selects = nil
	q.wheres = nil
	q.joins = nil
	q.groups = nil
	q.havings = nil
	q.orders = nil
	q.limit = nil
	q.offset = nil
	q.distinct = false
	q.distinctCols = nil
	q.aggregate = ""
	q.aggregateCol = ""
	q.rawSQL = ""
	q.rawArgs = nil
	q.lockForUpdate = false
	q.sharedLock = false
	q.omitColumns = nil
	q.withRelations = nil
	q.relationConstraints = nil
	q.withCountQueries = nil
	q.withExistsQueries = nil
	q.includeSoftDeleted = false
	q.onlySoftDeleted = false
	q.excludeSoftDeleted = false
	q.buildError = nil
	q.cacheEnabled = false
	q.cacheKey = ""
	q.cacheTTL = q.cacheDefaultTTL
	q.cacheTags = nil
	q.cacheReplaySafe = false
	q.cacheGenerations = nil
	q.cacheGenerationCapture = false
}

// UpdateOrInsert updates a record if it exists, or creates it if it doesn't.
// The operation is performed atomically within a transaction to prevent race conditions.
func (q *Query) UpdateOrInsert(attributes any, values any) error {
	defer q.resetStatement()
	// If already in a transaction, proceed without nesting
	if q.inTransaction {
		return q.updateOrInsertInTransaction(attributes, values)
	}

	// Wrap the entire operation in a transaction for atomicity
	return q.Transaction(func(tx orm.Query) error {
		txQ, ok := tx.(*Query)
		if !ok {
			return fmt.Errorf("unexpected transaction type: %T", tx)
		}
		return txQ.updateOrInsertInTransaction(attributes, values)
	})
}

// updateOrInsertInTransaction performs the actual UpdateOrInsert logic within a transaction.
func (q *Query) updateOrInsertInTransaction(attributes any, values any) error {
	// Handle nil attributes - just create with values
	if attributes == nil {
		return q.Create(values)
	}

	// Build an update query with WHERE conditions from attributes
	updateQ := q.Clone().(*Query)
	if attrs, ok := attributes.(map[string]any); ok {
		for col, val := range attrs {
			updateQ.Where(col, val)
		}
	} else {
		// For structs, extract fields and build WHERE conditions
		cols, vals, err := NewBuilder(q).extractSingleColumnsAndValues(attributes)
		if err != nil {
			return fmt.Errorf("failed to extract columns and values from attributes: %w", err)
		}
		for i, col := range cols {
			updateQ.Where(col, vals[i])
		}
	}

	// Attempt update first; if rows were affected, the record exists.
	// This avoids the check-then-act (TOCTOU) race condition.
	result, err := updateQ.Update(values)
	if err != nil {
		return err
	}
	if result.RowsAffected > 0 {
		return nil
	}

	// No rows affected, record doesn't exist - create it
	// Merge attributes and values for the insert
	if attrsMap, ok := attributes.(map[string]any); ok {
		if valsMap, ok := values.(map[string]any); ok {
			// Merge both maps
			merged := make(map[string]any)
			for k, v := range attrsMap {
				merged[k] = v
			}
			for k, v := range valsMap {
				merged[k] = v
			}
			return q.Create(merged)
		} else {
			// Attributes is map, values is struct - merge them
			merged := make(map[string]any)
			for k, v := range attrsMap {
				merged[k] = v
			}
			// Extract struct fields and add to merged map
			cols, vals, err := NewBuilder(q).extractSingleColumnsAndValues(values)
			if err == nil {
				for i, col := range cols {
					merged[col] = vals[i]
				}
			}
			return q.Create(merged)
		}
	}

	// For struct values or mixed types, just create with values
	return q.Create(values)
}
