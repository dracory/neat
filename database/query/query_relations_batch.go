package query

import (
	"database/sql/driver"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/association"
	"github.com/dracory/neat/support/str"
)

type relationNode struct {
	name       string
	path       string
	children   map[string]*relationNode
	childOrder []*relationNode
}

func buildRelationTree(relations []string) ([]*relationNode, error) {
	roots := make([]*relationNode, 0, len(relations))
	byName := make(map[string]*relationNode)

	for _, relation := range relations {
		if strings.TrimSpace(relation) == "" {
			return nil, fmt.Errorf("relation name cannot be empty")
		}
		parts := strings.Split(relation, ".")
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				return nil, fmt.Errorf("invalid relation path %q", relation)
			}
		}

		root, ok := byName[parts[0]]
		if !ok {
			root = &relationNode{name: parts[0], path: parts[0], children: make(map[string]*relationNode)}
			byName[parts[0]] = root
			roots = append(roots, root)
		}

		current := root
		path := parts[0]
		for _, part := range parts[1:] {
			path += "." + part
			child, ok := current.children[part]
			if !ok {
				child = &relationNode{name: part, path: path, children: make(map[string]*relationNode)}
				current.children[part] = child
				current.childOrder = append(current.childOrder, child)
			}
			current = child
		}
	}

	return roots, nil
}

func relationRootType(v reflect.Value) reflect.Type {
	if !v.IsValid() {
		return nil
	}
	t := v.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	return t
}

func collectRelationParents(v reflect.Value) []reflect.Value {
	if !v.IsValid() {
		return nil
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}

	switch v.Kind() {
	case reflect.Struct:
		return []reflect.Value{v}
	case reflect.Slice, reflect.Array:
		parents := make([]reflect.Value, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			elem := v.Index(i)
			for elem.Kind() == reflect.Interface {
				if elem.IsNil() {
					break
				}
				elem = elem.Elem()
			}
			for elem.Kind() == reflect.Pointer {
				if elem.IsNil() {
					break
				}
				elem = elem.Elem()
			}
			if elem.IsValid() && elem.Kind() == reflect.Struct {
				parents = append(parents, elem)
			}
		}
		return parents
	default:
		return nil
	}
}

func relationTypeFromFieldType(fieldType reflect.Type) (reflect.Type, error) {
	switch fieldType.Kind() {
	case reflect.Pointer:
		relationType := fieldType.Elem()
		if relationType.Kind() == reflect.Struct {
			return relationType, nil
		}
	case reflect.Slice:
		relationType := fieldType.Elem()
		if relationType.Kind() == reflect.Pointer {
			relationType = relationType.Elem()
		}
		if relationType.Kind() == reflect.Struct {
			return relationType, nil
		}
	}
	return nil, fmt.Errorf("relation field type %s is not a pointer or slice of structs", fieldType)
}

func validateRelationNodes(modelType reflect.Type, nodes []*relationNode) error {
	if modelType == nil {
		return fmt.Errorf("cannot validate relations on a non-struct destination")
	}
	for _, node := range nodes {
		field, ok := modelType.FieldByName(node.name)
		if !ok {
			return fmt.Errorf("relation %s not found on %s", node.path, modelType.Name())
		}
		if !field.IsExported() {
			return fmt.Errorf("relation %s on %s is not exported", node.path, modelType.Name())
		}
		relationType, err := relationTypeFromFieldType(field.Type)
		if err != nil {
			return fmt.Errorf("relation %s on %s is unsupported: %w", node.path, modelType.Name(), err)
		}
		if len(node.childOrder) > 0 {
			if err := validateRelationNodes(relationType, node.childOrder); err != nil {
				return err
			}
		}
	}
	return nil
}

func (q *Query) relationConstraint(node *relationNode) func(orm.Query) orm.Query {
	if q.relationConstraints == nil {
		return nil
	}
	if constraint, ok := q.relationConstraints[node.path]; ok {
		return constraint
	}
	return nil
}

func hasExplicitTableName(model any) bool {
	_, ok := model.(interface{ TableName() string })
	return ok
}

func relationFallbackTableName(relation string) string {
	tableName := str.Of(relation).Snake().String()
	if !strings.HasSuffix(tableName, "s") {
		tableName += "s"
	}
	return tableName
}

func (q *Query) buildRelationBaseQuery(relationType reflect.Type, node *relationNode, fallbackTableName ...string) (*Query, error) {
	relatedModel := reflect.New(relationType).Interface()
	relatedQuery := q.newQuery().Model(relatedModel).(*Query)
	if len(fallbackTableName) > 0 && fallbackTableName[0] != "" && !hasExplicitTableName(relatedModel) {
		relatedQuery.table = fallbackTableName[0]
	}
	relatedQuery.includeSoftDeleted = q.includeSoftDeleted
	relatedQuery.onlySoftDeleted = q.onlySoftDeleted
	relatedQuery.excludeSoftDeleted = q.excludeSoftDeleted
	relatedQuery = relatedQuery.Select("*").(*Query)

	if constraint := q.relationConstraint(node); constraint != nil {
		constrained, ok := constraint(relatedQuery).(*Query)
		if !ok || constrained == nil {
			return nil, fmt.Errorf("constraint for relation %s did not return a query", node.path)
		}
		relatedQuery = constrained
	}
	relatedQuery = relatedQuery.applyScopes()
	if relatedQuery.buildError != nil {
		return nil, relatedQuery.buildError
	}
	return relatedQuery, nil
}

func groupRelationWheres(relatedQuery *Query) {
	if len(relatedQuery.wheres) == 0 {
		return
	}
	relatedQuery.wheres[0]._type = "and"
	relatedQuery.wheres[0].query = "( " + relatedQuery.wheres[0].query
	relatedQuery.wheres[len(relatedQuery.wheres)-1].query += ")"
}

func prependRelationMembership(relatedQuery *Query, column string, values []any) {
	membership := manyToManyMembershipClauses(relatedQuery, relationColumnReference(relatedQuery, column), values)
	relatedQuery.wheres = append(membership, relatedQuery.wheres...)
}

func relationInBatchSize(q *Query) int {
	if q.driver == nil {
		return 500
	}
	switch q.driver.Dialect() {
	case "sqlite", "turso", "array", "oracle":
		return 500
	case "sqlserver":
		return 1000
	default:
		return 1000
	}
}

func chunkRelationValues(values []any, size int) [][]any {
	if size <= 0 {
		size = 500
	}
	chunks := make([][]any, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		chunks = append(chunks, values[start:end])
	}
	return chunks
}

func normalizeRelationKey(value any) any {
	if value == nil {
		return nil
	}
	if v := reflect.ValueOf(value); v.IsValid() && v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	if valuer, ok := value.(driver.Valuer); ok {
		if valuerValue, err := valuer.Value(); err == nil {
			value = valuerValue
		}
	}
	if value == nil {
		return nil
	}
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	value = v.Interface()
	if bytes, ok := value.([]byte); ok {
		return string(bytes)
	}
	return value
}

func relationKeyIdentity(value any) string {
	value = normalizeRelationKey(value)
	if value == nil {
		return "<nil>"
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return "s:" + v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return fmt.Sprintf("n:%d", v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprintf("n:%d", v.Uint())
	case reflect.Float32, reflect.Float64:
		floatValue := v.Float()
		if math.Trunc(floatValue) == floatValue {
			return fmt.Sprintf("n:%d", int64(floatValue))
		}
		return fmt.Sprintf("f:%v", floatValue)
	case reflect.Bool:
		return fmt.Sprintf("b:%t", v.Bool())
	}
	return fmt.Sprintf("%T:%v", value, value)
}

func isZeroRelationKey(value any) bool {
	value = normalizeRelationKey(value)
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	return !v.IsValid() || v.IsZero()
}

type relationKeySet struct {
	values     []any
	parentKeys []string
}

func collectRelationKeys(parents []reflect.Value, key string, dialect string) (relationKeySet, error) {
	result := relationKeySet{parentKeys: make([]string, len(parents))}
	seen := make(map[string]bool)
	for i, parent := range parents {
		value, err := relationKeyValue(parent, key, dialect)
		if err != nil {
			return result, err
		}
		identity := relationKeyIdentity(value)
		if isZeroRelationKey(value) {
			continue
		}
		result.parentKeys[i] = identity
		if seen[identity] {
			continue
		}
		seen[identity] = true
		result.values = append(result.values, value)
	}
	return result, nil
}

const relationKeyMetadataColumn = "__neat_relation_key"
const relationKeyInputAlias = "__neat_relation_keys"
const relationKeyInputOrdinalColumn = "__neat_ordinal"
const relationKeyInputKeyColumn = "__neat_key"
const relationRowKeyMetadataColumn = "__neat_relation_row_key"

type relationLoadedRow struct {
	value          reflect.Value
	key            any
	keyIdentity    string
	rawKeyIdentity string
}

func relationBatchSizeForValues(q *Query, values []any) int {
	return relationInBatchSize(q)
}

func countRelationBindingArgs(args []any) int {
	return len(args)
}

func countRelationWhereBindingArgs(query string, args []any, dialect string) int {
	if len(args) == 1 {
		if slice, ok := toAnySlice(args[0]); ok {
			placeholders := make([]string, len(slice))
			for i := range slice {
				placeholders[i] = "?"
			}
			if _, expanded := expandInPlaceholders(query, placeholders, dialect); expanded {
				return len(slice)
			}
		}
	}
	return countRelationBindingArgs(args)
}

func countRelationQueryBindings(q *Query) int {
	count := len(q.tableArgs)
	dialect := scanDialect(q)
	for _, selected := range q.selects {
		count += countRelationBindingArgs(selected.args)
	}
	for _, join := range q.joins {
		count += countRelationBindingArgs(join.args)
	}
	for _, where := range q.wheres {
		count += countRelationWhereBindingArgs(where.query, where.args, dialect)
	}
	for _, having := range q.havings {
		count += countRelationWhereBindingArgs(having.query, having.args, dialect)
	}
	return count
}

func relationBatchSizeForQuery(q *Query, relatedQuery *Query, values []any) int {
	size := relationBatchSizeForValues(q, values)
	if q.driver == nil || q.driver.Dialect() != "sqlserver" || relationUsesMaterializedKeyInput(q) {
		return size
	}
	remaining := 2100 - countRelationQueryBindings(relatedQuery)
	if remaining < 2 {
		remaining = 2
	}
	if budgeted := remaining / 2; budgeted < size {
		size = budgeted
	}
	if size < 1 {
		return 1
	}
	return size
}

func relationUsesValuesKeyInput(q *Query) bool {
	return q.driver == nil || q.driver.Dialect() == "sqlite" || q.driver.Dialect() == "turso"
}

func relationKeyInputOrdinalColumnName(q *Query) string {
	return relationKeyInputOrdinalColumn
}

func relationKeyInputKeyColumnName(q *Query) string {
	return relationKeyInputKeyColumn
}

func relationUsesMaterializedKeyInput(q *Query) bool {
	if q.driver == nil {
		return true
	}
	switch q.driver.Dialect() {
	case "sqlite", "turso", "mysql":
		return true
	default:
		return false
	}
}

func relationSupportsKeyInputJoin(q *Query) bool {
	if q.driver == nil {
		return true
	}
	switch q.driver.Dialect() {
	case "sqlite", "turso", "mysql", "postgres", "sqlserver", "oracle":
		return true
	default:
		return false
	}
}

func relationRowQualifier(table string) string {
	table = strings.TrimSpace(table)
	qualifier := baseTableQualifier(table)
	if qualifier == "" {
		qualifier = derivedTableAlias(table)
	}
	if qualifier == "" {
		if strings.Contains(table, "(") {
			return ""
		}
		qualifier = table
	}
	if index := strings.LastIndex(qualifier, "."); index >= 0 {
		qualifier = qualifier[index+1:]
	}
	return strings.TrimSpace(qualifier)
}

func derivedTableAlias(table string) string {
	table = strings.TrimSpace(table)
	if !strings.HasPrefix(table, "(") {
		return ""
	}
	depth := 0
	end := -1
	for i := 0; i < len(table); i++ {
		switch table[i] {
		case '\'', '"', '`':
			quote := table[i]
			i++
			for i < len(table) {
				if table[i] != quote {
					i++
					continue
				}
				if i+1 < len(table) && table[i+1] == quote {
					i += 2
					continue
				}
				break
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				end = i
				i = len(table)
			}
		}
	}
	if end < 0 {
		return ""
	}
	rest := strings.TrimSpace(table[end+1:])
	if len(rest) >= 2 && strings.EqualFold(rest[:2], "as") && (len(rest) == 2 || strings.ContainsRune(" \t\r\n", rune(rest[2]))) {
		rest = strings.TrimSpace(rest[2:])
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], "\"`")
}

func relationQualifiedColumn(q *Query, column string) string {
	builder := NewBuilder(q)
	if strings.Contains(column, ".") {
		return builder.quoteIdentifier(column)
	}
	qualifier := relationRowQualifier(q.table)
	if qualifier == "" {
		return builder.quoteIdentifier(column)
	}
	return builder.quoteIdentifier(qualifier + "." + column)
}

func relationColumnReference(q *Query, column string) string {
	if strings.Contains(column, ".") {
		return column
	}
	qualifier := relationRowQualifier(q.table)
	if qualifier == "" {
		return column
	}
	return qualifier + "." + column
}

func relationKeyInputUnionSQL(q *Query, count int, materializeKeys bool) string {
	builder := NewBuilder(q)
	ordinalColumn := builder.quoteIdentifier(relationKeyInputOrdinalColumnName(q))
	keyColumn := builder.quoteIdentifier(relationKeyInputKeyColumnName(q))
	if materializeKeys && relationUsesValuesKeyInput(q) {
		rows := make([]string, count)
		for i := 0; i < count; i++ {
			rows[i] = fmt.Sprintf("(?, %d)", i)
		}
		return fmt.Sprintf("SELECT column1 AS %s, column2 AS %s FROM (VALUES %s)", keyColumn, ordinalColumn, strings.Join(rows, ", "))
	}
	fromDual := ""
	if q.driver != nil && q.driver.Dialect() == "oracle" {
		fromDual = " FROM DUAL"
	}
	selects := make([]string, count)
	for i := 0; i < count; i++ {
		if materializeKeys {
			selects[i] = fmt.Sprintf("SELECT ? AS %s, %d AS %s%s", keyColumn, i, ordinalColumn, fromDual)
		} else {
			selects[i] = fmt.Sprintf("SELECT %d AS %s%s", i, ordinalColumn, fromDual)
		}
	}
	return strings.Join(selects, " UNION ALL ")
}

func addRelationKeyInputJoin(relatedQuery *Query, column string, values []any) {
	builder := NewBuilder(relatedQuery)
	materializeKeys := relationUsesMaterializedKeyInput(relatedQuery)
	inputSQL := relationKeyInputUnionSQL(relatedQuery, len(values), materializeKeys)
	inputAlias := builder.quoteIdentifier(relationKeyInputAlias)
	inputOrdinal := builder.quoteIdentifier(relationKeyInputAlias + "." + relationKeyInputOrdinalColumnName(relatedQuery))
	inputKey := builder.quoteIdentifier(relationKeyInputAlias + "." + relationKeyInputKeyColumnName(relatedQuery))
	targetColumn := relationQualifiedColumn(relatedQuery, column)
	joinCondition := ""
	if materializeKeys {
		joinCondition = fmt.Sprintf("%s = %s", targetColumn, inputKey)
	} else {
		conditions := make([]string, len(values))
		for i := range values {
			conditions[i] = fmt.Sprintf("(%s = ? AND %s = %d)", targetColumn, inputOrdinal, i)
		}
		joinCondition = strings.Join(conditions, " OR ")
	}
	joinSQL := fmt.Sprintf("(%s) %s ON %s", inputSQL, inputAlias, joinCondition)
	relatedQuery.Join(joinSQL, builder.convertTimeArgs(values)...)
}

func qualifyRelationWildcardSelect(relatedQuery *Query) {
	if relatedQuery.driver == nil || relatedQuery.driver.Dialect() != "oracle" {
		return
	}
	builder := NewBuilder(relatedQuery)
	for i, selectedColumn := range relatedQuery.selects {
		if selectedColumn.expr != "*" {
			continue
		}
		// Oracle does not accept a bare "*" alongside additional select
		// expressions, so expand it to the base table's qualified star.
		relatedQuery.selects[i].expr = builder.quoteIdentifier(relationRowQualifier(relatedQuery.table)) + ".*"
		break
	}
}

func addRelationOrdinalMetadataSelect(relatedQuery *Query) {
	qualifyRelationWildcardSelect(relatedQuery)
	builder := NewBuilder(relatedQuery)
	ordinal := builder.quoteIdentifier(relationKeyInputAlias + "." + relationKeyInputOrdinalColumnName(relatedQuery))
	alias := builder.quoteIdentifier(relationKeyMetadataColumn)
	relatedQuery.Select(fmt.Sprintf("%s AS %s", ordinal, alias))
}

func addRelationRowKeyMetadataSelect(relatedQuery *Query, column string) {
	builder := NewBuilder(relatedQuery)
	alias := builder.quoteIdentifier(relationRowKeyMetadataColumn)
	relatedQuery.Select(fmt.Sprintf("%s AS %s", relationQualifiedColumn(relatedQuery, column), alias))
}

func addRelationRawKeyMetadataSelect(relatedQuery *Query, column string) {
	qualifyRelationWildcardSelect(relatedQuery)
	builder := NewBuilder(relatedQuery)
	alias := builder.quoteIdentifier(relationKeyMetadataColumn)
	relatedQuery.Select(fmt.Sprintf("%s AS %s", relationQualifiedColumn(relatedQuery, column), alias))
}

func relationKeyOrdinal(value any) (int, bool) {
	value = normalizeRelationKey(value)
	if value == nil {
		return 0, false
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		floatValue := v.Float()
		if math.Trunc(floatValue) == floatValue {
			return int(floatValue), true
		}
	case reflect.String:
		if intValue, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return int(intValue), true
		}
		if floatValue, err := strconv.ParseFloat(v.String(), 64); err == nil && math.Trunc(floatValue) == floatValue {
			return int(floatValue), true
		}
	}
	return 0, false
}

func (q *Query) executeRelationSelect(conn rowsQuerier, relatedQuery *Query, relationType reflect.Type, relation, kind string, metadataRequired ...bool) ([]relationLoadedRow, error) {
	if conn == nil {
		return nil, fmt.Errorf("database connection is nil")
	}
	if relatedQuery.buildError != nil {
		return nil, relatedQuery.buildError
	}

	builder := NewBuilder(relatedQuery)
	querySQL, args := builder.BuildSelect()
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, q.failQuery(querySQL, args, start, fmt.Errorf("failed to query %s relation %s: %w", kind, relation, err))
	}
	q.logQuery(querySQL, args, start)
	defer func() { _ = rows.Close() }()

	columns, err := rows.Columns()
	if err != nil {
		return nil, q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to get columns for %s relation %s: %w", kind, relation, err))
	}
	metadataIndex := -1
	rowKeyMetadataIndex := -1
	for i, column := range columns {
		if strings.EqualFold(column, relationKeyMetadataColumn) {
			metadataIndex = i
		}
		if strings.EqualFold(column, relationRowKeyMetadataColumn) {
			rowKeyMetadataIndex = i
		}
	}
	requireMetadata := len(metadataRequired) == 0 || metadataRequired[0]
	if requireMetadata && metadataIndex < 0 {
		return nil, fmt.Errorf("relation key metadata column missing for %s relation %s", kind, relation)
	}

	result := make([]relationLoadedRow, 0)
	for rows.Next() {
		dest := reflect.New(relationType)
		destValue := dest.Elem()
		values := structScanDests(destValue, columns)
		var metadataValue any
		var rowKeyMetadataValue any
		if metadataIndex >= 0 {
			values[metadataIndex] = &metadataValue
		}
		if rowKeyMetadataIndex >= 0 {
			values[rowKeyMetadataIndex] = &rowKeyMetadataValue
		}
		if err := rows.Scan(values...); err != nil {
			return nil, q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to scan row for %s relation %s: %w", kind, relation, err))
		}
		copyScanResults(destValue, columns, values)
		key := normalizeScanValue(metadataValue)
		rawKeyIdentity := ""
		if rowKeyMetadataIndex >= 0 {
			rawKeyIdentity = relationKeyIdentity(normalizeScanValue(rowKeyMetadataValue))
		}
		result = append(result, relationLoadedRow{value: destValue, key: key, keyIdentity: relationKeyIdentity(key), rawKeyIdentity: rawKeyIdentity})
	}
	if err := rows.Err(); err != nil {
		return nil, q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("error iterating %s relation %s rows: %w", kind, relation, err))
	}
	return result, nil
}

func (q *Query) queryRelationRowsInBatches(baseQuery *Query, buildQuery func() (*Query, error), conn rowsQuerier, relationType reflect.Type, node *relationNode, keyColumn string, values []any, kind string) ([]relationLoadedRow, error) {
	if len(values) == 0 {
		return nil, nil
	}
	useUnmaterializedJoinRows := q.driver != nil && q.driver.Dialect() == "oracle" && baseQuery != nil && len(baseQuery.joins) > 0
	rows := make([]relationLoadedRow, 0)
	if useUnmaterializedJoinRows {
		for _, value := range values {
			relatedQuery, err := buildQuery()
			if err != nil {
				return nil, err
			}
			groupRelationWheres(relatedQuery)
			prependRelationMembership(relatedQuery, keyColumn, []any{value})
			if len(relatedQuery.selects) > 1 {
				qualifyRelationWildcardSelect(relatedQuery)
			}
			valueRows, err := q.executeRelationSelect(conn, relatedQuery, relationType, node.path, kind, false)
			if err != nil {
				return nil, err
			}
			keyIdentity := relationKeyIdentity(value)
			for rowIndex, row := range valueRows {
				row.key = value
				row.keyIdentity = keyIdentity
				valueRows[rowIndex] = row
			}
			rows = append(rows, valueRows...)
		}
		return rows, nil
	}

	chunks := chunkRelationValues(values, relationBatchSizeForQuery(q, baseQuery, values))
	for i, chunk := range chunks {
		relatedQuery := baseQuery
		if i > 0 || relatedQuery == nil {
			var err error
			relatedQuery, err = buildQuery()
			if err != nil {
				return nil, err
			}
		}
		groupRelationWheres(relatedQuery)
		useInputJoin := relationSupportsKeyInputJoin(q)
		if useInputJoin {
			if !relationUsesMaterializedKeyInput(q) {
				prependRelationMembership(relatedQuery, keyColumn, chunk)
			}
			addRelationKeyInputJoin(relatedQuery, keyColumn, chunk)
			addRelationOrdinalMetadataSelect(relatedQuery)
			if kind == "many-to-many" {
				addRelationRowKeyMetadataSelect(relatedQuery, keyColumn)
			}
		} else {
			prependRelationMembership(relatedQuery, keyColumn, chunk)
			addRelationRawKeyMetadataSelect(relatedQuery, keyColumn)
		}
		chunkRows, err := q.executeRelationSelect(conn, relatedQuery, relationType, node.path, kind)
		if err != nil {
			return nil, err
		}
		if useInputJoin {
			for rowIndex, row := range chunkRows {
				ordinal, ok := relationKeyOrdinal(row.key)
				if !ok || ordinal < 0 || ordinal >= len(chunk) {
					return nil, fmt.Errorf("invalid relation key ordinal for %s relation %s", kind, node.path)
				}
				row.keyIdentity = relationKeyIdentity(chunk[ordinal])
				chunkRows[rowIndex] = row
			}
		}
		rows = append(rows, chunkRows...)
	}
	return rows, nil
}

func relationFieldByName(parent reflect.Value, name string) (reflect.Value, error) {
	if !parent.IsValid() || parent.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("relation parent is not a struct")
	}
	structField, ok := parent.Type().FieldByName(name)
	if !ok {
		return reflect.Value{}, fmt.Errorf("relation field %s not found on %s", name, parent.Type().Name())
	}
	current := parent
	for _, index := range structField.Index {
		for current.Kind() == reflect.Pointer {
			if current.IsNil() {
				if !current.CanSet() {
					return reflect.Value{}, fmt.Errorf("embedded pointer for relation field %s on %s is nil and cannot be allocated", name, parent.Type().Name())
				}
				current.Set(reflect.New(current.Type().Elem()))
			}
			current = current.Elem()
		}
		if current.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("cannot traverse embedded field for relation %s on %s", name, parent.Type().Name())
		}
		current = current.Field(index)
	}
	if !current.IsValid() {
		return reflect.Value{}, fmt.Errorf("relation field %s not found on %s", name, parent.Type().Name())
	}
	return current, nil
}

func relationFieldForParents(parents []reflect.Value, node *relationNode) (reflect.Value, error) {
	if len(parents) == 0 {
		return reflect.Value{}, fmt.Errorf("no parent records for relation %s", node.path)
	}
	field, err := relationFieldByName(parents[0], node.name)
	if err != nil {
		return reflect.Value{}, fmt.Errorf("relation %s not found on %s", node.path, parents[0].Type().Name())
	}
	return field, nil
}

func initializeEmptyRelationFields(parents []reflect.Value, node *relationNode) error {
	for _, parent := range parents {
		field, err := relationFieldByName(parent, node.name)
		if err != nil {
			return fmt.Errorf("relation %s not found on %s", node.path, parent.Type().Name())
		}
		if !field.CanSet() {
			return fmt.Errorf("relation %s on %s cannot be set; destination must be addressable", node.path, parent.Type().Name())
		}
		if field.Kind() == reflect.Slice {
			field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		} else if field.Kind() == reflect.Pointer {
			field.Set(reflect.Zero(field.Type()))
		}
	}
	return nil
}

func appendRelationRow(slice reflect.Value, row reflect.Value) reflect.Value {
	elemType := slice.Type().Elem()
	if elemType.Kind() == reflect.Pointer {
		ptr := reflect.New(row.Type())
		ptr.Elem().Set(row)
		return reflect.Append(slice, ptr)
	}
	return reflect.Append(slice, row)
}

func copyRelationRowPointer(row reflect.Value) reflect.Value {
	ptr := reflect.New(row.Type())
	ptr.Elem().Set(row)
	return ptr
}

func (q *Query) loadHasManyBatchInternal(parents []reflect.Value, node *relationNode, conn rowsQuerier, allowPerParentFallback bool) error {
	field, err := relationFieldForParents(parents, node)
	if err != nil {
		return err
	}
	relationType, err := relationTypeFromFieldType(field.Type())
	if err != nil {
		return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
	}
	if err := initializeEmptyRelationFields(parents, node); err != nil {
		return err
	}

	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	parentKeys, err := collectRelationKeys(parents, "id", dialect)
	if err != nil {
		return fmt.Errorf("failed to get local key for has-many relation %s: %w", node.path, err)
	}
	if len(parentKeys.values) == 0 {
		return nil
	}

	baseQuery, err := q.buildRelationBaseQuery(relationType, node)
	if err != nil {
		return err
	}
	limited := baseQuery.limit != nil || baseQuery.offset != nil
	if limited && allowPerParentFallback && len(parents) > 1 {
		for _, parent := range parents {
			if err := q.loadHasManyBatchInternal([]reflect.Value{parent}, node, conn, false); err != nil {
				return err
			}
		}
		return nil
	}

	parentTypeName := q.getParentTypeName(parents[0])
	if parentTypeName == "" {
		return fmt.Errorf("could not determine parent type name for relation %s", node.path)
	}
	foreignKeyColumn := buildForeignKeyColumn(parentTypeName)
	buildQuery := func() (*Query, error) { return q.buildRelationBaseQuery(relationType, node) }
	rows, err := q.queryRelationRowsInBatches(baseQuery, buildQuery, conn, relationType, node, foreignKeyColumn, parentKeys.values, "has-many")
	if err != nil {
		return err
	}

	rowsByParent := make(map[string][]reflect.Value)
	for _, row := range rows {
		rowsByParent[row.keyIdentity] = append(rowsByParent[row.keyIdentity], row.value)
	}

	for i, parent := range parents {
		parentField, err := relationFieldByName(parent, node.name)
		if err != nil {
			return err
		}
		slice := reflect.MakeSlice(parentField.Type(), 0, 0)
		for _, row := range rowsByParent[parentKeys.parentKeys[i]] {
			slice = appendRelationRow(slice, row)
		}
		parentField.Set(slice)
	}
	return nil
}

func relationForeignKeyCandidate(parent reflect.Value, relation string, dialect string) (string, bool) {
	snake := str.Of(relation).Snake().String()
	for _, candidate := range []string{snake + "_id", relation + "ID", snake + "id"} {
		field, _ := association.GetFieldByTagOrNameForDialect(parent, candidate, dialect)
		if field.IsValid() {
			return candidate, true
		}
	}
	return "", false
}

func (q *Query) loadBelongsToBatchInternal(parents []reflect.Value, node *relationNode, foreignKey string, conn rowsQuerier, allowPerParentFallback bool) error {
	field, err := relationFieldForParents(parents, node)
	if err != nil {
		return err
	}
	relationType, err := relationTypeFromFieldType(field.Type())
	if err != nil {
		return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
	}
	if err := initializeEmptyRelationFields(parents, node); err != nil {
		return err
	}

	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	foreignKeys, err := collectRelationKeys(parents, foreignKey, dialect)
	if err != nil {
		return fmt.Errorf("failed to get foreign key for relation %s: %w", node.path, err)
	}
	if len(foreignKeys.values) == 0 {
		return nil
	}

	baseQuery, err := q.buildRelationBaseQuery(relationType, node, relationFallbackTableName(node.name))
	if err != nil {
		return err
	}
	limited := baseQuery.limit != nil || baseQuery.offset != nil
	if limited && allowPerParentFallback && len(parents) > 1 {
		for _, parent := range parents {
			if err := q.loadBelongsToBatchInternal([]reflect.Value{parent}, node, foreignKey, conn, false); err != nil {
				return err
			}
		}
		return nil
	}
	buildQuery := func() (*Query, error) {
		return q.buildRelationBaseQuery(relationType, node, relationFallbackTableName(node.name))
	}
	rows, err := q.queryRelationRowsInBatches(baseQuery, buildQuery, conn, relationType, node, "id", foreignKeys.values, "belongs-to")
	if err != nil {
		return err
	}

	rowsByID := make(map[string]reflect.Value)
	for _, row := range rows {
		rowsByID[row.keyIdentity] = row.value
	}

	for i, parent := range parents {
		row, ok := rowsByID[foreignKeys.parentKeys[i]]
		if !ok {
			continue
		}
		parentField, err := relationFieldByName(parent, node.name)
		if err != nil {
			return err
		}
		parentField.Set(copyRelationRowPointer(row))
	}
	return nil
}

func (q *Query) loadHasOneBatchInternal(parents []reflect.Value, node *relationNode, conn rowsQuerier, allowPerParentFallback bool) error {
	field, err := relationFieldForParents(parents, node)
	if err != nil {
		return err
	}
	relationType, err := relationTypeFromFieldType(field.Type())
	if err != nil {
		return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
	}
	if err := initializeEmptyRelationFields(parents, node); err != nil {
		return err
	}

	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	parentKeys, err := collectRelationKeys(parents, "id", dialect)
	if err != nil {
		return fmt.Errorf("failed to get local key for has-one relation %s: %w", node.path, err)
	}
	if len(parentKeys.values) == 0 {
		return nil
	}

	baseQuery, err := q.buildRelationBaseQuery(relationType, node, relationFallbackTableName(node.name))
	if err != nil {
		return err
	}
	limited := baseQuery.limit != nil || baseQuery.offset != nil
	if limited && allowPerParentFallback && len(parents) > 1 {
		for _, parent := range parents {
			if err := q.loadHasOneBatchInternal([]reflect.Value{parent}, node, conn, false); err != nil {
				return err
			}
		}
		return nil
	}

	parentTypeName := q.getParentTypeName(parents[0])
	if parentTypeName == "" {
		return fmt.Errorf("could not determine parent type name for relation %s", node.path)
	}
	foreignKeyColumn := buildForeignKeyColumn(parentTypeName)
	buildQuery := func() (*Query, error) {
		return q.buildRelationBaseQuery(relationType, node, relationFallbackTableName(node.name))
	}
	rows, err := q.queryRelationRowsInBatches(baseQuery, buildQuery, conn, relationType, node, foreignKeyColumn, parentKeys.values, "has-one")
	if err != nil {
		return err
	}

	rowsByParent := make(map[string]reflect.Value)
	for _, row := range rows {
		if _, exists := rowsByParent[row.keyIdentity]; !exists {
			rowsByParent[row.keyIdentity] = row.value
		}
	}

	for i, parent := range parents {
		row, ok := rowsByParent[parentKeys.parentKeys[i]]
		if !ok {
			continue
		}
		parentField, err := relationFieldByName(parent, node.name)
		if err != nil {
			return err
		}
		parentField.Set(copyRelationRowPointer(row))
	}
	return nil
}

func (q *Query) loadPointerRelationBatch(parents []reflect.Value, node *relationNode, conn rowsQuerier) error {
	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	if foreignKey, ok := relationForeignKeyCandidate(parents[0], node.name, dialect); ok {
		return q.loadBelongsToBatchInternal(parents, node, foreignKey, conn, true)
	}
	return q.loadHasOneBatchInternal(parents, node, conn, true)
}

func (q *Query) manyToManyPivotRows(conn rowsQuerier, cfg association.ManyToManyConfig, parentIDs []any, relation string) (map[string]map[string]bool, []any, error) {
	membership := make(map[string]map[string]bool)
	relatedIDs := make([]any, 0)
	relatedSeen := make(map[string]bool)
	if len(parentIDs) == 0 {
		return membership, relatedIDs, nil
	}

	placeholder := func(n int) string { return "?" }
	if q.driver != nil {
		placeholder = q.driver.Placeholder
	}
	builder := NewBuilder(q)
	inputAlias := builder.quoteIdentifier(relationKeyInputAlias)
	inputOrdinal := builder.quoteIdentifier(relationKeyInputAlias + "." + relationKeyInputOrdinalColumnName(q))
	foreignPivotKey := builder.quoteIdentifier(cfg.ForeignPivotKey)
	relatedPivotKey := builder.quoteIdentifier(cfg.RelatedPivotKey)
	pivotTable := builder.quoteIdentifier(cfg.PivotTable)
	for _, chunk := range chunkRelationValues(parentIDs, relationBatchSizeForValues(q, parentIDs)) {
		useInputJoin := relationSupportsKeyInputJoin(q)
		pivotSQL := ""
		duplicateKeyArgs := false
		if useInputJoin {
			materializeKeys := relationUsesMaterializedKeyInput(q)
			inputSQL := relationKeyInputUnionSQL(q, len(chunk), materializeKeys)
			if materializeKeys {
				inputKey := builder.quoteIdentifier(relationKeyInputAlias + "." + relationKeyInputKeyColumnName(q))
				pivotSQL = fmt.Sprintf("SELECT %s, %s FROM %s JOIN (%s) %s ON %s = %s",
					inputOrdinal, relatedPivotKey, pivotTable, inputSQL, inputAlias, foreignPivotKey, inputKey)
			} else {
				conditions := make([]string, len(chunk))
				membershipPlaceholders := make([]string, len(chunk))
				for i := range chunk {
					conditions[i] = fmt.Sprintf("(%s = %s AND %s = %d)", foreignPivotKey, placeholder(i+1), inputOrdinal, i)
					membershipPlaceholders[i] = placeholder(len(chunk) + i + 1)
				}
				pivotSQL = fmt.Sprintf("SELECT %s, %s FROM %s JOIN (%s) %s ON %s WHERE %s IN (%s)",
					inputOrdinal, relatedPivotKey, pivotTable, inputSQL, inputAlias, strings.Join(conditions, " OR "), foreignPivotKey, strings.Join(membershipPlaceholders, ", "))
				duplicateKeyArgs = true
			}
		} else {
			placeholders := make([]string, len(chunk))
			for i := range chunk {
				placeholders[i] = placeholder(i + 1)
			}
			pivotSQL = fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IN (%s)",
				foreignPivotKey, relatedPivotKey, pivotTable, foreignPivotKey, strings.Join(placeholders, ", "))
		}
		queryArgs := append([]any{}, chunk...)
		if duplicateKeyArgs {
			queryArgs = append(queryArgs, chunk...)
		}
		queryArgs = builder.convertTimeArgs(queryArgs)
		ctx, cancel := q.timeoutContext()
		start := time.Now()
		rows, err := conn.QueryContext(ctx, pivotSQL, queryArgs...)
		if err != nil {
			cancel()
			return nil, nil, q.failQuery(pivotSQL, queryArgs, start, fmt.Errorf("failed to query pivot table for many-to-many relation %s: %w", relation, err))
		}
		q.logQuery(pivotSQL, queryArgs, start)

		for rows.Next() {
			var parentOrdinalValue any
			var relatedID any
			if err := rows.Scan(&parentOrdinalValue, &relatedID); err != nil {
				_ = rows.Close()
				cancel()
				return nil, nil, q.failQueryAfterLog(pivotSQL, queryArgs, start, fmt.Errorf("failed to scan pivot keys for many-to-many relation %s: %w", relation, err))
			}
			parentIdentity := ""
			if useInputJoin {
				ordinal, ok := relationKeyOrdinal(parentOrdinalValue)
				if !ok || ordinal < 0 || ordinal >= len(chunk) {
					_ = rows.Close()
					cancel()
					return nil, nil, fmt.Errorf("invalid pivot parent key ordinal for many-to-many relation %s", relation)
				}
				parentIdentity = relationKeyIdentity(chunk[ordinal])
			} else {
				parentIdentity = relationKeyIdentity(normalizeScanValue(parentOrdinalValue))
			}
			relatedID = normalizeScanValue(relatedID)
			relatedIdentity := relationKeyIdentity(relatedID)
			if membership[parentIdentity] == nil {
				membership[parentIdentity] = make(map[string]bool)
			}
			membership[parentIdentity][relatedIdentity] = true
			if !relatedSeen[relatedIdentity] {
				relatedSeen[relatedIdentity] = true
				relatedIDs = append(relatedIDs, normalizeRelationKey(relatedID))
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			cancel()
			return nil, nil, q.failQueryAfterLog(pivotSQL, queryArgs, start, fmt.Errorf("error iterating pivot rows for many-to-many relation %s: %w", relation, err))
		}
		_ = rows.Close()
		cancel()
	}
	return membership, relatedIDs, nil
}

func (q *Query) loadManyToManyConstrainedSingleParent(parent reflect.Value, node *relationNode, cfg association.ManyToManyConfig, baseQuery *Query, parentKey any, conn rowsQuerier) error {
	_, relatedIDs, err := q.manyToManyPivotRows(conn, cfg, []any{parentKey}, node.path)
	if err != nil {
		return err
	}
	if len(relatedIDs) == 0 {
		return nil
	}

	groupRelationWheres(baseQuery)
	prependRelationMembership(baseQuery, cfg.RelatedKey, relatedIDs)
	addRelationRawKeyMetadataSelect(baseQuery, cfg.RelatedKey)

	field, err := relationFieldByName(parent, node.name)
	if err != nil {
		return err
	}
	relationType, err := relationTypeFromFieldType(field.Type())
	if err != nil {
		return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
	}
	rows, err := q.executeRelationSelect(conn, baseQuery, relationType, node.path, "many-to-many")
	if err != nil {
		return err
	}
	slice := reflect.MakeSlice(field.Type(), 0, len(rows))
	for _, row := range rows {
		slice = appendRelationRow(slice, row.value)
	}
	field.Set(slice)
	return nil
}

func (q *Query) loadManyToManyBatchInternal(parents []reflect.Value, node *relationNode, cfg association.ManyToManyConfig, conn rowsQuerier, allowPerParentFallback bool) error {
	if err := validManyToManyIdentifiers(cfg); err != nil {
		return err
	}
	if conn == nil {
		return fmt.Errorf("database connection is nil")
	}
	field, err := relationFieldForParents(parents, node)
	if err != nil {
		return err
	}
	relationType, err := relationTypeFromFieldType(field.Type())
	if err != nil {
		return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
	}
	if err := initializeEmptyRelationFields(parents, node); err != nil {
		return err
	}

	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	parentKeys, err := collectRelationKeys(parents, cfg.LocalKey, dialect)
	if err != nil {
		return fmt.Errorf("failed to get local key for many-to-many relation %s: %w", node.path, err)
	}
	if len(parentKeys.values) == 0 {
		return nil
	}

	baseQuery, err := q.buildRelationBaseQuery(relationType, node)
	if err != nil {
		return err
	}
	requiresPerParentQuery := baseQuery.limit != nil || baseQuery.offset != nil || len(baseQuery.orders) > 0
	if requiresPerParentQuery {
		if allowPerParentFallback && len(parents) > 1 {
			for _, parent := range parents {
				if err := q.loadManyToManyBatchInternal([]reflect.Value{parent}, node, cfg, conn, false); err != nil {
					return err
				}
			}
			return nil
		}
		return q.loadManyToManyConstrainedSingleParent(parents[0], node, cfg, baseQuery, parentKeys.values[0], conn)
	}

	membership, relatedIDs, err := q.manyToManyPivotRows(conn, cfg, parentKeys.values, node.path)
	if err != nil {
		return err
	}
	if len(relatedIDs) == 0 {
		return nil
	}

	buildQuery := func() (*Query, error) { return q.buildRelationBaseQuery(relationType, node) }
	rows, err := q.queryRelationRowsInBatches(baseQuery, buildQuery, conn, relationType, node, cfg.RelatedKey, relatedIDs, "many-to-many")
	if err != nil {
		return err
	}

	keyIndexByIdentity := make(map[string]int)
	for index, value := range relatedIDs {
		identity := relationKeyIdentity(value)
		if _, exists := keyIndexByIdentity[identity]; !exists {
			keyIndexByIdentity[identity] = index
		}
	}
	type orderedRow struct {
		key      string
		rawKey   string
		keyIndex int
		value    reflect.Value
		ordinal  bool
	}
	orderedRows := make([]orderedRow, 0, len(rows))
	for _, row := range rows {
		rawKey := row.rawKeyIdentity
		if rawKey == "" {
			rawKey = row.keyIdentity
		}
		_, hasOrdinal := relationKeyOrdinal(row.key)
		orderedRows = append(orderedRows, orderedRow{key: row.keyIdentity, rawKey: rawKey, keyIndex: keyIndexByIdentity[row.keyIdentity], value: row.value, ordinal: hasOrdinal})
	}

	for i, parent := range parents {
		parentField, err := relationFieldByName(parent, node.name)
		if err != nil {
			return err
		}
		slice := reflect.MakeSlice(parentField.Type(), 0, 0)
		parentMembership := membership[parentKeys.parentKeys[i]]
		firstKeyIndexByRawKey := make(map[string]int)
		for _, row := range orderedRows {
			if !row.ordinal || !parentMembership[row.key] {
				continue
			}
			firstKeyIndex, exists := firstKeyIndexByRawKey[row.rawKey]
			if !exists || row.keyIndex < firstKeyIndex {
				firstKeyIndexByRawKey[row.rawKey] = row.keyIndex
			}
		}
		for _, row := range orderedRows {
			if !parentMembership[row.key] {
				continue
			}
			if row.ordinal && row.keyIndex != firstKeyIndexByRawKey[row.rawKey] {
				continue
			}
			slice = appendRelationRow(slice, row.value)
		}
		parentField.Set(slice)
	}
	return nil
}

func collectRelationChildren(parents []reflect.Value, node *relationNode) ([]reflect.Value, error) {
	children := make([]reflect.Value, 0)
	for _, parent := range parents {
		field, err := relationFieldByName(parent, node.name)
		if err != nil {
			return nil, err
		}
		switch field.Kind() {
		case reflect.Pointer:
			if !field.IsNil() && field.Elem().Kind() == reflect.Struct {
				children = append(children, field.Elem())
			}
		case reflect.Slice:
			for i := 0; i < field.Len(); i++ {
				elem := field.Index(i)
				for elem.Kind() == reflect.Pointer {
					if elem.IsNil() {
						break
					}
					elem = elem.Elem()
				}
				if elem.IsValid() && elem.Kind() == reflect.Struct {
					children = append(children, elem)
				}
			}
		}
	}
	return children, nil
}

func (q *Query) loadRelationNodes(parents []reflect.Value, nodes []*relationNode, conn rowsQuerier) error {
	for _, node := range nodes {
		field, err := relationFieldForParents(parents, node)
		if err != nil {
			return err
		}

		switch field.Kind() {
		case reflect.Slice:
			relationType, err := relationTypeFromFieldType(field.Type())
			if err != nil {
				return fmt.Errorf("relation %s is unsupported: %w", node.path, err)
			}
			if cfg, ok := q.manyToManyConfigForRelation(parents[0], node.name, relationType); ok {
				if err := q.loadManyToManyBatchInternal(parents, node, cfg, conn, true); err != nil {
					return err
				}
			} else if err := q.loadHasManyBatchInternal(parents, node, conn, true); err != nil {
				return err
			}
		case reflect.Pointer:
			if err := q.loadPointerRelationBatch(parents, node, conn); err != nil {
				return err
			}
		default:
			return fmt.Errorf("relation %s on %s must be a pointer or slice relation", node.path, parents[0].Type().Name())
		}

		if len(node.childOrder) > 0 {
			children, err := collectRelationChildren(parents, node)
			if err != nil {
				return err
			}
			if len(children) > 0 {
				if err := q.loadRelationNodes(children, node.childOrder, conn); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (q *Query) loadRelationTreeWithConn(v reflect.Value, conn rowsQuerier) error {
	if len(q.withRelations) == 0 {
		return nil
	}
	nodes, err := buildRelationTree(q.withRelations)
	if err != nil {
		return err
	}
	rootType := relationRootType(v)
	if err := validateRelationNodes(rootType, nodes); err != nil {
		return err
	}
	parents := collectRelationParents(v)
	if len(parents) == 0 {
		return nil
	}
	return q.loadRelationNodes(parents, nodes, conn)
}
