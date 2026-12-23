package query

import (
	"fmt"
	"strings"

	"github.com/dracory/neat/contracts/database/orm"
)

// Select adds columns to the select clause.
func (q *Query) Select(query any, args ...any) orm.Query {
	var queryStr string
	var processedArgs []any

	if fn, ok := query.(func(orm.Query) orm.Query); ok {
		subQuery := fn(q.newQuery())
		subSQL, subArgs := buildEmbeddedSelect(subQuery.(*Query))
		if len(args) > 0 {
			alias := fmt.Sprintf("%v", args[0])
			if !isTableIdentifier(alias) {
				if q.buildError == nil {
					q.buildError = fmt.Errorf("invalid subquery alias: %q", alias)
				}
				return q
			}
			queryStr = fmt.Sprintf("(%s) as %s", subSQL, NewBuilder(q).quoteIdentifier(alias))
		} else {
			queryStr = fmt.Sprintf("(%s)", subSQL)
		}
		processedArgs = append(processedArgs, subArgs...)
	} else {
		if slice, ok := query.([]string); ok {
			// Quote plain identifiers so reserved-word columns (e.g. "group")
			// are emitted safely; raw expressions pass through untouched.
			builder := NewBuilder(q)
			quoted := make([]string, len(slice))
			for i, col := range slice {
				if isValidColumnReference(col) {
					quoted[i] = builder.quoteIdentifier(col)
				} else {
					quoted[i] = col
				}
			}
			queryStr = strings.Join(quoted, ", ")
		} else if raw, ok := query.(RawExpression); ok {
			queryStr = raw.SQL
			args = append(raw.Args, args...)
		} else {
			// Plain string: pass through as a raw SQL expression (caller responsible for safety)
			queryStr = fmt.Sprintf("%v", query)
		}

		processedArgs = make([]any, 0)
		searchIndex := 0

		for _, arg := range args {
			hasPlaceholder := false
			foundIndex := strings.Index(queryStr[searchIndex:], "?")
			if foundIndex != -1 {
				hasPlaceholder = true
				foundIndex += searchIndex
			}

			if raw, ok := arg.(RawExpression); ok {
				if hasPlaceholder {
					queryStr = queryStr[:foundIndex] + raw.SQL + queryStr[foundIndex+1:]
					processedArgs = append(processedArgs, raw.Args...)
					searchIndex = foundIndex + len(raw.SQL)
				} else {
					queryStr = fmt.Sprintf("%s, %s", queryStr, raw.SQL)
					processedArgs = append(processedArgs, raw.Args...)
					searchIndex = len(queryStr)
				}
				continue
			}

			if fn, ok := arg.(func(orm.Query) orm.Query); ok {
				subQuery := fn(q.Clone().(*Query))
				subSQL, subArgs := buildEmbeddedSelect(subQuery.(*Query))

				subSQLExpr := fmt.Sprintf("(%s)", subSQL)
				if hasPlaceholder {
					queryStr = queryStr[:foundIndex] + subSQLExpr + queryStr[foundIndex+1:]
					searchIndex = foundIndex + len(subSQLExpr)
				} else {
					queryStr = fmt.Sprintf("%s, %s", queryStr, subSQLExpr)
					searchIndex = len(queryStr)
				}
				processedArgs = append(processedArgs, subArgs...)
				continue
			}

			if hasPlaceholder {
				// If the argument is a simple value (not RawExpression or subquery),
				// and it corresponds to a ?, we keep the ? and add to processedArgs.
				// However, if the user intended to replace ? with a literal value (like 1),
				// our logic might be slightly different from what they expect if they mix styles.
				// But standard behavior for Select("?", 1) is to keep ? and bind 1.
				processedArgs = append(processedArgs, arg)
				searchIndex = foundIndex + 1
			} else {
				queryStr = fmt.Sprintf("%s, %v", queryStr, arg)
				searchIndex = len(queryStr)
			}
		}
	}
	q.selects = append(q.selects, selectClause{expr: queryStr, args: processedArgs})
	return q
}

// Where adds a where clause to the query.
// Supports Laravel-style syntax: Where("column", "value") automatically uses = operator.
// With exactly one argument the first parameter is either a column reference
// (identifier or table.column, quoted for the dialect) or a simple
// "operand OP ?" condition; anything else is rejected. With zero or several
// arguments, Where("expr", args...) is raw SQL and callers must not pass
// untrusted input as expr.
func (q *Query) Where(query any, args ...any) orm.Query {
	return q.addWhere("and", "Where", query, args)
}

// addWhere appends an AND/OR where clause, applying the Laravel-style
// shorthand ("column", "value") -> "column = ?" for single-argument calls.
func (q *Query) addWhere(clauseType, method string, query any, args []any) orm.Query {
	queryStr := fmt.Sprintf("%v", query)
	if len(args) == 1 {
		if isValidColumnReference(queryStr) {
			// Laravel-style: Where("column", "value") -> Where("column = ?", "value")
			queryStr = fmt.Sprintf("%s = ?", NewBuilder(q).quoteIdentifier(queryStr))
		} else if !isSingleValueCondition(queryStr) {
			// A one-value clause must be a column shorthand or a simple
			// "operand OP ?" condition; anything else ("1=1 OR id",
			// "name=? OR 1=1") is a mistyped shorthand or an injection attempt.
			return q.invalidColumnError(method, queryStr)
		}
	}
	q.wheres = append(q.wheres, whereClause{_type: clauseType, query: queryStr, args: args})
	return q
}

// containsOperator checks if a string contains SQL comparison operators
// Uses string matching to avoid false positives from column names containing operator-like strings
func containsOperator(s string) bool {
	upper := strings.ToUpper(s)

	// Check for comparison operators with optional whitespace
	// These patterns ensure operators are properly spaced to avoid matching column names
	operators := []string{
		" = ", " != ", " <> ", " > ", " < ", " >= ", " <= ",
		" LIKE ", " NOT LIKE ", " IN ", " NOT IN ", " BETWEEN ", " NOT BETWEEN ",
	}

	for _, op := range operators {
		if strings.Contains(upper, op) {
			return true
		}
	}

	// Also check for operators at start or end (e.g., "= value" or "value =")
	if strings.HasPrefix(upper, "= ") || strings.HasPrefix(upper, "!= ") ||
		strings.HasPrefix(upper, "<> ") || strings.HasPrefix(upper, "> ") ||
		strings.HasPrefix(upper, "< ") || strings.HasPrefix(upper, ">= ") ||
		strings.HasPrefix(upper, "<= ") {
		return true
	}

	if strings.HasSuffix(upper, " =") || strings.HasSuffix(upper, " !=") ||
		strings.HasSuffix(upper, " <>") || strings.HasSuffix(upper, " >") ||
		strings.HasSuffix(upper, " <") || strings.HasSuffix(upper, " >=") ||
		strings.HasSuffix(upper, " <=") {
		return true
	}

	// Check for operators without spaces (e.g., "name=?", "age>5")
	// Must be preceded/followed by non-operator character or ? to avoid false positives
	// Pattern: operator must be between word boundaries or next to ?
	noSpaceOps := []string{"=", "!=", "<>", ">", "<", ">=", "<="}
	for _, op := range noSpaceOps {
		// Check if operator exists in string
		idx := strings.Index(upper, op)
		if idx == -1 {
			continue
		}

		// Check character before operator (if any)
		before := ""
		if idx > 0 {
			before = string(upper[idx-1])
		}

		// Check character after operator (if any)
		after := ""
		if idx+len(op) < len(upper) {
			after = string(upper[idx+len(op)])
		}

		// Valid if:
		// - Before is empty or alphanumeric/underscore (column name)
		// - After is empty or ? or space or alphanumeric/underscore
		beforeValid := before == "" || isWordChar(before)
		afterValid := after == "" || after == "?" || after == " " || isWordChar(after)

		if beforeValid && afterValid {
			return true
		}
	}

	return false
}

// isWordChar checks if a character is alphanumeric or underscore
func isWordChar(c string) bool {
	return (c >= "A" && c <= "Z") || (c >= "0" && c <= "9") || c == "_"
}

// Filter is an alias for Where, providing Django-style syntax.
// Supports Django-style syntax: Filter("column", "value") automatically uses = operator.
func (q *Query) Filter(query any, args ...any) orm.Query {
	return q.Where(query, args...)
}

// OrWhere adds an or where clause to the query.
// Supports Laravel-style syntax: OrWhere("column", "value") automatically uses = operator.
// The single-argument form follows the same rules as Where.
func (q *Query) OrWhere(query any, args ...any) orm.Query {
	return q.addWhere("or", "OrWhere", query, args)
}

// Order adds an order by clause to the query.
// Accepts column references ("name DESC") and simple function expressions
// ("LENGTH(name) DESC"); anything else is rejected as an invalid column name.
func (q *Query) Order(value any) orm.Query {
	expr := fmt.Sprintf("%v", value)
	upperExpr := strings.ToUpper(expr)
	if strings.HasSuffix(upperExpr, " DESC") {
		expr = strings.TrimSuffix(expr, " DESC")
		expr = strings.TrimSuffix(expr, " desc")
		if !isValidOrderExpression(expr) {
			return q.invalidColumnError("Order", expr)
		}
		q.orders = append(q.orders, orderClause{column: expr, direction: dirDesc})
	} else if strings.HasSuffix(upperExpr, " ASC") {
		expr = strings.TrimSuffix(expr, " ASC")
		expr = strings.TrimSuffix(expr, " asc")
		if !isValidOrderExpression(expr) {
			return q.invalidColumnError("Order", expr)
		}
		q.orders = append(q.orders, orderClause{column: expr, direction: dirAsc})
	} else {
		if !isValidOrderExpression(expr) {
			return q.invalidColumnError("Order", expr)
		}
		q.orders = append(q.orders, orderClause{column: expr, direction: dirAsc})
	}
	return q
}

// OrderBy adds an order by clause with direction.
func (q *Query) OrderBy(column string, direction ...string) orm.Query {
	dir := dirAsc
	if len(direction) > 0 {
		dir = strings.ToLower(direction[0])
		if dir != dirAsc && dir != dirDesc {
			dir = dirAsc
		}
	}
	// Validate column is a valid identifier, table.column reference, or
	// simple function expression (e.g. "LENGTH(name)")
	if !isValidOrderExpression(column) {
		return q.invalidColumnError("OrderBy", column)
	}
	q.orders = append(q.orders, orderClause{column: column, direction: dir})
	return q
}

// OrderByDesc adds an order by clause with desc direction.
func (q *Query) OrderByDesc(column string) orm.Query {
	if !isValidOrderExpression(column) {
		return q.invalidColumnError("OrderByDesc", column)
	}
	q.orders = append(q.orders, orderClause{column: column, direction: dirDesc})
	return q
}

// Limit adds a limit clause to the query.
func (q *Query) Limit(limit int) orm.Query {
	q.limit = &limit
	return q
}

// Offset adds an offset clause to the query.
func (q *Query) Offset(offset int) orm.Query {
	q.offset = &offset
	return q
}

// Distinct adds distinct to the query.
func (q *Query) Distinct(args ...any) orm.Query {
	q.distinct = true
	if len(args) > 0 {
		q.distinctCols = make([]string, 0)
		for _, arg := range args {
			col := fmt.Sprintf("%v", arg)
			// Validate column name is a valid identifier or table.column reference
			if isValidColumnReference(col) {
				q.distinctCols = append(q.distinctCols, col)
			} else {
				return q.invalidColumnError("Distinct", col)
			}
		}
	}
	return q
}

// Join adds a join clause to the query.
func (q *Query) Join(query string, args ...any) orm.Query {
	q.joins = append(q.joins, joinClause{_type: "JOIN", query: query, args: args})
	return q
}

// LeftJoin adds a left join clause to the query.
func (q *Query) LeftJoin(query string, args ...any) orm.Query {
	q.joins = append(q.joins, joinClause{_type: "LEFT JOIN", query: query, args: args})
	return q
}

// RightJoin adds a right join clause to the query.
func (q *Query) RightJoin(query string, args ...any) orm.Query {
	q.joins = append(q.joins, joinClause{_type: "RIGHT JOIN", query: query, args: args})
	return q
}

// CrossJoin adds a cross join clause to the query.
func (q *Query) CrossJoin(query string, args ...any) orm.Query {
	q.joins = append(q.joins, joinClause{_type: "CROSS JOIN", query: query, args: args})
	return q
}

// Group adds a group by clause to the query.
func (q *Query) Group(name string) orm.Query {
	if !isValidColumnReference(name) {
		return q.invalidColumnError("Group", name)
	}
	q.groups = append(q.groups, name)
	return q
}

// Having adds a having clause to the query.
func (q *Query) Having(query any, args ...any) orm.Query {
	queryStr := fmt.Sprintf("%v", query)
	processedArgs := make([]any, 0, len(args))
	slots := findQuestionMarkPlaceholders(queryStr, scanDialect(q), len(args))
	slotIndex := 0
	lastCopied := 0
	var rewritten strings.Builder
	rewritten.Grow(len(queryStr))

	for _, arg := range args {
		if fn, ok := arg.(func(orm.Query) orm.Query); ok {
			subQuery := fn(q.Clone().(*Query))
			subSQL, subArgs := buildEmbeddedSelect(subQuery.(*Query))
			if slotIndex < len(slots) {
				position := slots[slotIndex]
				slotIndex++
				rewritten.WriteString(queryStr[lastCopied:position])
				rewritten.WriteString("(")
				rewritten.WriteString(subSQL)
				rewritten.WriteString(")")
				lastCopied = position + 1
			} else {
				processedArgs = append(processedArgs, fmt.Sprintf("(%s)", subSQL))
			}
			processedArgs = append(processedArgs, subArgs...)
			continue
		}

		if slotIndex < len(slots) {
			position := slots[slotIndex]
			slotIndex++
			rewritten.WriteString(queryStr[lastCopied : position+1])
			lastCopied = position + 1
		}
		processedArgs = append(processedArgs, arg)
	}
	rewritten.WriteString(queryStr[lastCopied:])
	q.havings = append(q.havings, havingClause{query: rewritten.String(), args: processedArgs})
	return q
}
