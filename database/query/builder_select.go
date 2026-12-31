package query

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/support/str"
)

func (b *Builder) quoteModelColumn(column string) string {
	if len(b.query.joins) == 0 || strings.Contains(column, ".") {
		return b.quoteIdentifier(column)
	}
	qualifier := baseTableQualifier(b.query.table)
	if qualifier == "" {
		return b.quoteIdentifier(column)
	}
	return b.quoteIdentifier(qualifier + "." + column)
}

func baseTableQualifier(table string) string {
	table = strings.TrimSpace(table)
	if table == "" || strings.Contains(table, "(") {
		return ""
	}
	end := 0
	for end < len(table) {
		if table[end] == '"' || table[end] == '`' {
			quote := table[end]
			end++
			closed := false
			for end < len(table) {
				if table[end] != quote {
					end++
					continue
				}
				if end+1 < len(table) && table[end+1] == quote {
					end += 2
					continue
				}
				end++
				closed = true
				break
			}
			if !closed {
				return table
			}
		} else {
			for end < len(table) && table[end] != '.' && !strings.ContainsRune(" \t\r\n", rune(table[end])) {
				end++
			}
		}
		lookahead := end
		for lookahead < len(table) && strings.ContainsRune(" \t\r\n", rune(table[lookahead])) {
			lookahead++
		}
		if lookahead >= len(table) || table[lookahead] != '.' {
			break
		}
		end = lookahead + 1
		for end < len(table) && strings.ContainsRune(" \t\r\n", rune(table[end])) {
			end++
		}
	}
	if end == 0 {
		return ""
	}
	rest := strings.TrimSpace(table[end:])
	if rest == "" {
		return strings.TrimSpace(table[:end])
	}
	if len(rest) >= 2 && strings.EqualFold(rest[:2], "as") && (len(rest) == 2 || strings.ContainsRune(" \t\r\n", rune(rest[2]))) {
		rest = strings.TrimSpace(rest[2:])
	}
	return rest
}

// BuildSelect builds a SELECT query from the query state.
func (b *Builder) BuildSelect() (string, []any) {
	if b.query.rawSQL != "" {
		return b.query.rawSQL, b.query.rawArgs
	}

	var parts []string
	args := make([]any, 0)

	// SELECT clause
	if b.query.aggregate != "" {
		// When aggregate is set, ignore SELECT list and use aggregate function
		// Handle COUNT with DISTINCT
		if b.query.aggregate == "COUNT" && b.query.distinct {
			if len(b.query.distinctCols) > 0 {
				quotedCols := make([]string, len(b.query.distinctCols))
				for i, col := range b.query.distinctCols {
					if isTableIdentifier(col) {
						quotedCols[i] = b.quoteIdentifier(col)
					} else {
						quotedCols[i] = col
					}
				}
				parts = append(parts, fmt.Sprintf("SELECT COUNT(DISTINCT %s)", strings.Join(quotedCols, ", ")))
			} else if len(b.query.selects) > 0 {
				var selectParts []string
				for _, s := range b.query.selects {
					selectParts = append(selectParts, s.expr)
					args = append(args, s.args...)
				}
				parts = append(parts, fmt.Sprintf("SELECT COUNT(DISTINCT %s)", strings.Join(selectParts, ", ")))
			} else {
				parts = append(parts, fmt.Sprintf("SELECT %s(%s)", b.query.aggregate, b.quoteAggregateColumn()))
			}
		} else {
			parts = append(parts, fmt.Sprintf("SELECT %s(%s)", b.query.aggregate, b.quoteAggregateColumn()))
		}
	} else if len(b.query.selects) > 0 {
		// Get placeholder function for the dialect
		placeholderFunc := func(n int) string { return "?" }
		if b.query.driver != nil {
			placeholderFunc = b.query.driver.Placeholder
		}

		// Start placeholder index for SELECT clause
		placeholderIndex := 1
		var selectParts []string
		for _, s := range b.query.selects {
			replacedQuery, nextPlaceholderIndex := replaceQuestionMarkPlaceholders(s.expr, placeholderFunc, placeholderIndex, scanDialect(b.query), len(s.args))
			placeholderIndex = nextPlaceholderIndex
			selectParts = append(selectParts, replacedQuery)
			args = append(args, s.args...)
		}

		// Add count subqueries
		for _, cq := range b.query.withCountQueries {
			countSubquery := b.buildCountSubquery(cq, placeholderFunc, placeholderIndex)
			if countSubquery.sql == "" {
				continue // Skip this subquery if validation failed
			}
			selectParts = append(selectParts, fmt.Sprintf("(%s) AS %s", countSubquery.sql, b.quoteIdentifier(cq.column)))
			args = append(args, countSubquery.args...)
			placeholderIndex += len(countSubquery.args)
		}

		// Add exists subqueries
		for _, eq := range b.query.withExistsQueries {
			existsSubquery := b.buildExistsSubquery(eq, placeholderFunc, placeholderIndex)
			if existsSubquery.sql == "" {
				continue // Skip this subquery if validation failed
			}
			existsAlias := str.Of(eq.relation).Snake().String() + "_exists"
			selectParts = append(selectParts, fmt.Sprintf("(%s) AS %s", existsSubquery.sql, b.quoteIdentifier(existsAlias)))
			args = append(args, existsSubquery.args...)
			placeholderIndex += len(existsSubquery.args)
		}

		// Prepend DISTINCT if set
		if b.query.distinct {
			parts = append(parts, fmt.Sprintf("SELECT DISTINCT %s", strings.Join(selectParts, ", ")))
		} else {
			parts = append(parts, fmt.Sprintf("SELECT %s", strings.Join(selectParts, ", ")))
		}
	} else {
		// No explicit SELECT, derive from model. A model set via .Model()
		// always drives projection; an inferred model (from a dest/value)
		// only projects when every exported field has an explicit db tag —
		// untagged fields may be computed (e.g. PostsCount) rather than
		// real columns, so partially-tagged structs keep SELECT *.
		if b.query.model != nil {
			var cols []string
			if b.query.modelExplicit {
				cols = b.extractColumnNames(b.query.model)
			} else {
				cols = b.extractFullyTaggedColumnNames(b.query.model)
			}
			if len(cols) > 0 {
				// Filter out omitted columns
				var filteredCols []string
				computedColumns := make(map[string]bool)
				for _, cq := range b.query.withCountQueries {
					computedColumns[cq.column] = true
				}
				for _, eq := range b.query.withExistsQueries {
					computedColumns[str.Of(eq.relation).Snake().String()+"_exists"] = true
				}
				for _, col := range cols {
					omitted := computedColumns[col]
					for _, omit := range b.query.omitColumns {
						if omit == col {
							omitted = true
							break
						}
					}
					if !omitted {
						filteredCols = append(filteredCols, b.quoteModelColumn(col))
					}
				}
				if len(filteredCols) > 0 {
					parts = append(parts, fmt.Sprintf("SELECT %s", strings.Join(filteredCols, ", ")))
				} else {
					parts = append(parts, "SELECT *")
				}
			} else {
				parts = append(parts, "SELECT *")
			}
		} else {
			parts = append(parts, "SELECT *")
		}

		// Add count and exists subqueries to default SELECT
		placeholderIndex := 1
		if len(b.query.withCountQueries) > 0 || len(b.query.withExistsQueries) > 0 {
			placeholderFunc := func(n int) string { return "?" }
			if b.query.driver != nil {
				placeholderFunc = b.query.driver.Placeholder
			}

			for _, cq := range b.query.withCountQueries {
				countSubquery := b.buildCountSubquery(cq, placeholderFunc, placeholderIndex)
				if countSubquery.sql == "" {
					continue // Skip this subquery if validation failed
				}
				parts[0] = parts[0] + fmt.Sprintf(", (%s) AS %s", countSubquery.sql, b.quoteIdentifier(cq.column))
				args = append(args, countSubquery.args...)
				placeholderIndex += len(countSubquery.args)
			}

			for _, eq := range b.query.withExistsQueries {
				existsSubquery := b.buildExistsSubquery(eq, placeholderFunc, placeholderIndex)
				if existsSubquery.sql == "" {
					continue // Skip this subquery if validation failed
				}
				existsAlias := str.Of(eq.relation).Snake().String() + "_exists"
				parts[0] = parts[0] + fmt.Sprintf(", (%s) AS %s", existsSubquery.sql, b.quoteIdentifier(existsAlias))
				args = append(args, existsSubquery.args...)
				placeholderIndex += len(existsSubquery.args)
			}
		}
	}

	// FROM clause
	if b.query.table != "" {
		if strings.Contains(b.query.table, "(") && strings.Contains(b.query.table, ")") {
			// Subquery in FROM, don't quote
			// Get placeholder function for the dialect
			placeholderFunc := func(n int) string { return "?" }
			if b.query.driver != nil {
				placeholderFunc = b.query.driver.Placeholder
			}
			// Start placeholder index after SELECT clause parameters
			placeholderIndex := len(args) + 1
			replacedQuery, _ := replaceQuestionMarkPlaceholders(b.query.table, placeholderFunc, placeholderIndex, scanDialect(b.query), len(b.query.tableArgs))
			// Oracle doesn't support AS keyword for table aliases in subqueries
			if b.query.isOracle() {
				replacedQuery = b.stripTableAliasAS(replacedQuery)
			}
			parts = append(parts, fmt.Sprintf("FROM %s", replacedQuery))
		} else {
			tableName := b.query.table
			// Oracle doesn't support AS keyword for table aliases
			if b.query.isOracle() {
				tableName = b.stripTableAliasAS(tableName)
			}
			parts = append(parts, fmt.Sprintf("FROM %s", b.quoteIdentifier(tableName)))
		}
		args = append(args, b.query.tableArgs...)
	}

	// JOIN clauses
	if len(b.query.joins) > 0 {
		// Get placeholder function for the dialect
		placeholderFunc := func(n int) string { return "?" }
		if b.query.driver != nil {
			placeholderFunc = b.query.driver.Placeholder
		}

		// Start placeholder index after FROM clause parameters
		placeholderIndex := len(args) + 1
		for _, join := range b.query.joins {
			replacedQuery, nextPlaceholderIndex := replaceQuestionMarkPlaceholders(join.query, placeholderFunc, placeholderIndex, scanDialect(b.query), len(join.args))
			placeholderIndex = nextPlaceholderIndex
			// Oracle doesn't support AS keyword for table aliases in JOINs
			if b.query.isOracle() {
				replacedQuery = b.stripTableAliasAS(replacedQuery)
			}
			parts = append(parts, fmt.Sprintf("%s %s", join._type, replacedQuery))
			args = append(args, join.args...)
		}
	}

	// WHERE clauses (with automatic soft-delete filter). Number placeholders
	// after any SELECT, FROM, and JOIN bindings already emitted.
	whereParts, whereArgs := b.buildWheresWithSoftDeleteIndex(len(args) + 1)
	if whereParts != "" {
		parts = append(parts, fmt.Sprintf("WHERE %s", whereParts))
		args = append(args, whereArgs...)
	}

	// GROUP BY clauses
	if len(b.query.groups) > 0 {
		var quotedGroups []string
		for _, group := range b.query.groups {
			quotedGroups = append(quotedGroups, b.quoteIdentifier(group))
		}
		parts = append(parts, fmt.Sprintf("GROUP BY %s", strings.Join(quotedGroups, ", ")))
	}

	// HAVING clauses
	if len(b.query.havings) > 0 {
		// Get placeholder function for the dialect
		placeholderFunc := func(n int) string { return "?" }
		if b.query.driver != nil {
			placeholderFunc = b.query.driver.Placeholder
		}

		// Start placeholder index after WHERE clause parameters
		placeholderIndex := len(args) + 1
		var havingParts []string
		for _, having := range b.query.havings {
			replacedQuery, nextPlaceholderIndex := replaceQuestionMarkPlaceholders(having.query, placeholderFunc, placeholderIndex, scanDialect(b.query), len(having.args))
			placeholderIndex = nextPlaceholderIndex
			havingParts = append(havingParts, replacedQuery)
			args = append(args, having.args...)
		}
		parts = append(parts, fmt.Sprintf("HAVING %s", strings.Join(havingParts, " AND ")))
	}

	// ORDER BY clauses - skip for aggregate queries
	if b.query.aggregate == "" && len(b.query.orders) > 0 {
		var orderParts []string
		for _, order := range b.query.orders {
			// Don't quote function calls (e.g., RANDOM(), RAND())
			column := order.column
			if !strings.Contains(column, "(") {
				column = b.quoteIdentifier(column)
			}
			orderParts = append(orderParts, fmt.Sprintf("%s %s", column, order.direction))
		}
		parts = append(parts, fmt.Sprintf("ORDER BY %s", strings.Join(orderParts, ", ")))
	}

	// LIMIT and OFFSET clauses - skip for aggregate queries
	if b.query.aggregate == "" {
		// SQL Server uses TOP and OFFSET-FETCH instead of LIMIT-OFFSET
		// Oracle uses FETCH FIRST/OFFSET instead of LIMIT-OFFSET
		if b.query.isSQLServer() {
			if b.query.limit != nil {
				// Insert TOP after SELECT (or SELECT DISTINCT)
				for i, part := range parts {
					if strings.HasPrefix(part, "SELECT") {
						if strings.Contains(part, "SELECT DISTINCT") {
							// SELECT DISTINCT TOP N
							parts[i] = fmt.Sprintf("SELECT DISTINCT TOP %d%s", *b.query.limit, strings.TrimPrefix(part, "SELECT DISTINCT"))
						} else {
							// SELECT TOP N
							parts[i] = fmt.Sprintf("SELECT TOP %d%s", *b.query.limit, strings.TrimPrefix(part, "SELECT"))
						}
						break
					}
				}
			}
			// SQL Server requires ORDER BY for OFFSET-FETCH
			if b.query.offset != nil {
				// SQL Server requires ORDER BY when using OFFSET-FETCH
				// If no ORDER BY is specified, add a default ORDER BY
				// Note: This assumes the table has an 'id' column. If not, the query will fail
				// and the user should explicitly specify ORDER BY.
				if len(b.query.orders) == 0 {
					parts = append(parts, "ORDER BY "+b.quoteIdentifier("id"))
				}
				offsetValue := *b.query.offset
				fetchValue := 0
				if b.query.limit != nil {
					fetchValue = *b.query.limit
				} else {
					// If no limit specified, use a large value to fetch all remaining rows
					// SQL Server requires FETCH NEXT with OFFSET, cannot use OFFSET alone
					fetchValue = 2147483647 // Max int32 value
				}
				parts = append(parts, fmt.Sprintf("OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offsetValue, fetchValue))
			}
		} else if b.query.isOracle() {
			// Oracle uses FETCH FIRST/OFFSET syntax
			if b.query.limit != nil || b.query.offset != nil {
				// Oracle requires ORDER BY for OFFSET-FETCH
				// Note: This assumes the table has an 'id' column. If not, the query will fail
				// and the user should explicitly specify ORDER BY.
				if len(b.query.orders) == 0 {
					parts = append(parts, "ORDER BY "+b.quoteIdentifier("id"))
				}
				if b.query.offset != nil {
					offsetValue := *b.query.offset
					fetchValue := 0
					if b.query.limit != nil {
						fetchValue = *b.query.limit
					} else {
						// If no limit specified, use a large value to fetch all remaining rows
						fetchValue = 2147483647 // Max int32 value
					}
					parts = append(parts, fmt.Sprintf("OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offsetValue, fetchValue))
				} else if b.query.limit != nil {
					parts = append(parts, fmt.Sprintf("FETCH FIRST %d ROWS ONLY", *b.query.limit))
				}
			}
		} else if b.query.isAztables() {
			// Azure Table Storage supports LIMIT ($top) but not OFFSET.
			// Pagination is via continuation tokens, not OFFSET.
			if b.query.limit != nil {
				parts = append(parts, fmt.Sprintf("LIMIT %d", *b.query.limit))
			}
			// OFFSET is intentionally dropped — aztablessql does not accept it.
		} else {
			// Other databases use LIMIT-OFFSET
			if b.query.limit != nil {
				parts = append(parts, fmt.Sprintf("LIMIT %d", *b.query.limit))
			}
			if b.query.offset != nil {
				// SQLite requires LIMIT when using OFFSET
				if b.query.limit == nil && b.query.isSQLite() {
					parts = append(parts, "LIMIT -1")
				}
				parts = append(parts, fmt.Sprintf("OFFSET %d", *b.query.offset))
			}
		}
	}

	// Locking clauses - skip for aggregate queries
	// Skip lock clauses for SQLite as it doesn't support them
	// Skip lock clauses for Oracle when DISTINCT or GROUP BY is present (ORA-02014)
	// Skip lock clauses for Oracle when soft delete filter is present (ORA-02014)
	// Skip lock clauses for Oracle when LIMIT is present (ORA-02014)
	// Skip SharedLock for Oracle as it doesn't support LOCK IN SHARE MODE
	if b.query.aggregate == "" && !b.query.isSQLite() && !b.query.isAztables() {
		// Oracle doesn't support FOR UPDATE with DISTINCT, GROUP BY, soft delete filters, or LIMIT
		hasSoftDeleteFilter := hasSoftDeleteCapability(b.query.model) && !b.query.includeSoftDeleted && !b.query.onlySoftDeleted
		hasLimit := b.query.limit != nil
		if b.query.isOracle() && (b.query.distinct || len(b.query.groups) > 0 || hasSoftDeleteFilter || hasLimit) {
			// Skip locking clause for Oracle with DISTINCT/GROUP BY/soft delete filter/LIMIT
		} else if b.query.isOracle() && b.query.sharedLock {
			// Oracle doesn't support LOCK IN SHARE MODE, skip it
		} else if b.query.lockForUpdate {
			parts = append(parts, "FOR UPDATE")
		} else if b.query.sharedLock {
			if b.query.isPostgres() {
				parts = append(parts, "FOR SHARE")
			} else {
				parts = append(parts, "LOCK IN SHARE MODE")
			}
		}
	}

	return strings.Join(parts, " "), b.convertTimeArgs(args)
}

type subqueryResult struct {
	sql  string
	args []any
}

func (b *Builder) outerTableQualifier() string {
	qualifier := baseTableQualifier(b.query.table)
	if qualifier == "" {
		qualifier = b.query.table
	}
	return b.quoteIdentifier(qualifier)
}

func normalizeRelationTableName(table string) string {
	table = strings.TrimSpace(table)
	if table == "" {
		return ""
	}
	// Compare the base table rather than any alias or schema qualification.
	if fields := strings.Fields(table); len(fields) > 0 {
		table = fields[0]
	}
	if index := strings.LastIndex(table, "."); index >= 0 {
		table = table[index+1:]
	}
	table = strings.Trim(table, "`\"[]")
	return strings.ToLower(table)
}

func relationTablesShadow(relationTable, parentTable string) bool {
	relationTable = normalizeRelationTableName(relationTable)
	parentTable = normalizeRelationTableName(parentTable)
	return relationTable != "" && relationTable == parentTable
}

func replaceAllCaseInsensitive(text, old, replacement string) string {
	if old == "" {
		return text
	}
	lowerText := strings.ToLower(text)
	lowerOld := strings.ToLower(old)
	var result strings.Builder
	position := 0
	for {
		index := strings.Index(lowerText[position:], lowerOld)
		if index < 0 {
			break
		}
		index += position
		result.WriteString(text[position:index])
		result.WriteString(replacement)
		position = index + len(old)
	}
	result.WriteString(text[position:])
	return result.String()
}

func replaceRelationTableQualifier(whereSQL, relationTable, alias string) string {
	if relationTable == "" || alias == "" {
		return whereSQL
	}
	quoted := []struct{ open, close string }{{"`", "`"}, {"\"", "\""}, {"[", "]"}}
	for _, quote := range quoted {
		whereSQL = replaceAllCaseInsensitive(whereSQL, quote.open+relationTable+quote.close+".", quote.open+alias+quote.close+".")
	}
	return replaceAllCaseInsensitive(whereSQL, relationTable+".", alias+".")
}

// relationSubqueryTarget resolves the related table and model used by WithCount
// and WithExists. TableName() is authoritative; otherwise preserve the legacy
// relation-name fallback for chains that only use Table().
func (b *Builder) relationSubqueryTarget(relation string) (string, any) {
	fallbackTable := relationFallbackTableName(relation)
	if b.query.model == nil {
		return fallbackTable, nil
	}

	v := reflect.ValueOf(b.query.model)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return fallbackTable, nil
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
		elementType := v.Type().Elem()
		for elementType.Kind() == reflect.Pointer {
			elementType = elementType.Elem()
		}
		if elementType.Kind() != reflect.Struct {
			return fallbackTable, nil
		}
		v = reflect.New(elementType).Elem()
	}
	if v.Kind() != reflect.Struct {
		return fallbackTable, nil
	}

	field, ok := v.Type().FieldByName(relation)
	if !ok {
		return fallbackTable, nil
	}
	relationType, err := relationTypeFromFieldType(field.Type)
	if err != nil {
		return fallbackTable, nil
	}
	relatedModel := reflect.New(relationType).Interface()
	if hasExplicitTableName(relatedModel) {
		return b.query.newQuery().resolveTableName(relatedModel), relatedModel
	}
	return fallbackTable, relatedModel
}

func (b *Builder) buildRelationSubqueryWhere(relationTable string, relatedModel any, constraint func(orm.Query) orm.Query, startIndex int, innerAlias string) (string, []any) {
	tempQuery := b.query.newQuery()
	if relatedModel != nil {
		tempQuery = tempQuery.Model(relatedModel).(*Query)
	} else {
		tempQuery.table = relationTable
	}
	tempQuery.includeSoftDeleted = b.query.includeSoftDeleted
	tempQuery.onlySoftDeleted = b.query.onlySoftDeleted
	tempQuery.excludeSoftDeleted = b.query.excludeSoftDeleted

	if constraint != nil {
		constrained, ok := constraint(tempQuery).(*Query)
		if !ok || constrained == nil {
			return "", nil
		}
		tempQuery = constrained
	}
	tempQuery = tempQuery.applyScopes()
	groupRelationWheres(tempQuery)
	whereSQL, whereArgs := NewBuilder(tempQuery).buildWheresWithSoftDeleteIndex(startIndex)
	if innerAlias != "" {
		whereSQL = replaceRelationTableQualifier(whereSQL, relationTable, innerAlias)
	}
	return whereSQL, whereArgs
}

// buildCountSubquery builds a COUNT subquery for a relationship.
func (b *Builder) buildCountSubquery(cq countQuery, placeholderFunc func(int) string, startIndex int) subqueryResult {
	relationTable, relatedModel := b.relationSubqueryTarget(cq.relation)

	parentTypeName := ""
	if b.query.model != nil {
		v := reflect.ValueOf(b.query.model)
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		if v.Kind() == reflect.Struct {
			parentTypeName = v.Type().Name()
		}
	}

	foreignKeyColumn := ""
	if parentTypeName != "" {
		foreignKeyColumn = str.Of(parentTypeName).Snake().String() + "_id"
	} else if b.query.table != "" {
		tableName := strings.TrimSuffix(b.query.table, "s")
		foreignKeyColumn = tableName + "_id"
	}
	if foreignKeyColumn == "" {
		return subqueryResult{sql: "", args: nil}
	}

	innerTableSQL := b.quoteIdentifier(relationTable)
	foreignKeySQL := b.quoteIdentifier(foreignKeyColumn)
	innerAlias := ""
	if relationTablesShadow(relationTable, b.query.table) {
		innerAlias = "__neat_relation"
		innerTableSQL += " " + b.quoteIdentifier(innerAlias)
		foreignKeySQL = b.quoteIdentifier(innerAlias + "." + foreignKeyColumn)
	}
	subquerySQL := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s = %s.id",
		innerTableSQL,
		foreignKeySQL,
		b.outerTableQualifier())

	whereParts, whereArgs := b.buildRelationSubqueryWhere(relationTable, relatedModel, cq.constraint, startIndex, innerAlias)
	if whereParts != "" {
		subquerySQL += " AND (" + whereParts + ")"
	}
	return subqueryResult{sql: subquerySQL, args: whereArgs}
}

// buildExistsSubquery builds an EXISTS subquery for a relationship.
func (b *Builder) buildExistsSubquery(eq existsQuery, placeholderFunc func(int) string, startIndex int) subqueryResult {
	relationTable, relatedModel := b.relationSubqueryTarget(eq.relation)

	parentTypeName := ""
	if b.query.model != nil {
		v := reflect.ValueOf(b.query.model)
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		if v.Kind() == reflect.Struct {
			parentTypeName = v.Type().Name()
		}
	}

	foreignKeyColumn := ""
	if parentTypeName != "" {
		foreignKeyColumn = str.Of(parentTypeName).Snake().String() + "_id"
	} else if b.query.table != "" {
		tableName := strings.TrimSuffix(b.query.table, "s")
		foreignKeyColumn = tableName + "_id"
	}
	if foreignKeyColumn == "" {
		return subqueryResult{sql: "", args: nil}
	}

	innerTableSQL := b.quoteIdentifier(relationTable)
	foreignKeySQL := b.quoteIdentifier(foreignKeyColumn)
	innerAlias := ""
	if relationTablesShadow(relationTable, b.query.table) {
		innerAlias = "__neat_relation"
		innerTableSQL += " " + b.quoteIdentifier(innerAlias)
		foreignKeySQL = b.quoteIdentifier(innerAlias + "." + foreignKeyColumn)
	}
	subquerySQL := fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE %s = %s.id",
		innerTableSQL,
		foreignKeySQL,
		b.outerTableQualifier())

	whereParts, whereArgs := b.buildRelationSubqueryWhere(relationTable, relatedModel, eq.constraint, startIndex, innerAlias)
	if whereParts != "" {
		subquerySQL += " AND (" + whereParts + ")"
	}
	return subqueryResult{sql: subquerySQL + ")", args: whereArgs}
}
