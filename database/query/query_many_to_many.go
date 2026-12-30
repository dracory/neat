package query

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/dracory/neat/database/association"
	"github.com/dracory/neat/support/str"
)

// manyToManyConfigForRelation parses and completes many-to-many relation metadata.
func (q *Query) manyToManyConfigForRelation(v reflect.Value, relation string, relationType reflect.Type) (association.ManyToManyConfig, bool) {
	var cfg association.ManyToManyConfig
	var ok bool

	structField, fieldExists := v.Type().FieldByName(relation)
	if !fieldExists {
		return cfg, false
	}
	cfg, ok = association.ParseManyToManyTag(structField.Tag.Get("neat"))
	if !ok {
		cfg, ok = association.ParseManyToManyTag(structField.Tag.Get("gorm"))
	}
	if !ok {
		return cfg, false
	}

	parentTypeName := q.getParentTypeName(v)
	if cfg.ForeignPivotKey == "" && parentTypeName != "" {
		cfg.ForeignPivotKey = buildForeignKeyColumn(parentTypeName)
	}
	if cfg.RelatedPivotKey == "" {
		cfg.RelatedPivotKey = buildForeignKeyColumn(relationType.Name())
	}
	if cfg.LocalKey == "" {
		cfg.LocalKey = "id"
	}
	if cfg.RelatedKey == "" {
		cfg.RelatedKey = "id"
	}
	if cfg.PivotTable == "" && parentTypeName != "" {
		parentName := str.Of(parentTypeName).Snake().String()
		relatedName := str.Of(relationType.Name()).Snake().String()
		if !strings.HasSuffix(relatedName, "s") {
			relatedName += "s"
		}
		cfg.PivotTable = parentName + "_" + relatedName
	}

	return cfg, true
}

// relationKeyValue reads a key from a struct using the same explicit-tag-first
// resolution as association writes.
func relationKeyValue(v reflect.Value, key string, dialect string) (any, error) {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("key model is not a struct")
	}

	field, _ := association.GetFieldByTagOrNameForDialect(v, key, dialect)
	if !field.IsValid() {
		return nil, fmt.Errorf("key field %s not found", key)
	}
	if !field.CanInterface() {
		return nil, fmt.Errorf("key field %s is not accessible", key)
	}
	return field.Interface(), nil
}

func validManyToManyIdentifiers(cfg association.ManyToManyConfig) error {
	for label, identifier := range map[string]string{
		"pivot table":       cfg.PivotTable,
		"foreign pivot key": cfg.ForeignPivotKey,
		"related pivot key": cfg.RelatedPivotKey,
		"local key":         cfg.LocalKey,
		"related key":       cfg.RelatedKey,
	} {
		if !isSimpleIdentifier(identifier) {
			return fmt.Errorf("invalid many-to-many %s identifier: %q", label, identifier)
		}
	}
	return nil
}

func (q *Query) manyToManyPlaceholder(n int) string {
	if q.driver != nil {
		return q.driver.Placeholder(n)
	}
	return "?"
}

// prependManyToManyMembership makes pivot membership mandatory while preserving
// the boolean expression formed by relation constraints and scopes. Without the
// parentheses, a leading OR inside the optional expression could escape the
// required membership filter.
func prependManyToManyMembership(q *Query, column string, values []any) {
	if len(q.wheres) > 0 {
		q.wheres[0]._type = "and"
		q.wheres[0].query = "( " + q.wheres[0].query
		q.wheres[len(q.wheres)-1].query += ")"
	}
	membership := manyToManyMembershipClauses(q, column, values)
	q.wheres = append(membership, q.wheres...)
}

func manyToManyMembershipClauses(q *Query, column string, values []any) []whereClause {
	if len(values) == 0 {
		return []whereClause{{_type: "and", query: "1 = 0"}}
	}
	chunkSize := len(values)
	if q.driver != nil && q.driver.Dialect() == "oracle" && chunkSize > 1000 {
		chunkSize = 1000
	}
	if chunkSize == len(values) {
		return []whereClause{{
			_type: "and",
			query: fmt.Sprintf("%s IN (?)", NewBuilder(q).quoteIdentifier(column)),
			args:  []any{values},
		}}
	}

	clauses := make([]whereClause, 0, (len(values)+chunkSize-1)/chunkSize)
	for start := 0; start < len(values); start += chunkSize {
		end := start + chunkSize
		if end > len(values) {
			end = len(values)
		}
		clauseType := "or"
		query := fmt.Sprintf("%s IN (?)", NewBuilder(q).quoteIdentifier(column))
		if start == 0 {
			clauseType = "and"
			query = "( " + query
		}
		if end == len(values) {
			query += ")"
		}
		clauses = append(clauses, whereClause{_type: clauseType, query: query, args: []any{values[start:end]}})
	}
	return clauses
}

// loadManyToManyRelation loads a many-to-many relationship through its pivot table.
func (q *Query) loadManyToManyRelation(v reflect.Value, field reflect.Value, relation string, cfg association.ManyToManyConfig, conn rowsQuerier) error {
	if err := validManyToManyIdentifiers(cfg); err != nil {
		return err
	}
	if conn == nil {
		return fmt.Errorf("database connection is nil")
	}

	dialect := ""
	if q.driver != nil {
		dialect = q.driver.Dialect()
	}
	parentID, err := relationKeyValue(v, cfg.LocalKey, dialect)
	if err != nil {
		return fmt.Errorf("failed to get local key for many-to-many relation %s: %w", relation, err)
	}
	if parentID == nil || reflect.ValueOf(parentID).IsZero() {
		field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		return nil
	}

	pivotSQL := fmt.Sprintf("SELECT %s FROM %s WHERE %s = %s",
		cfg.RelatedPivotKey, cfg.PivotTable, cfg.ForeignPivotKey, q.manyToManyPlaceholder(1))
	ctx, cancel := q.timeoutContext()
	defer cancel()
	start := time.Now()
	pivotRows, err := conn.QueryContext(ctx, pivotSQL, parentID)
	if err != nil {
		return q.failQuery(pivotSQL, []any{parentID}, start, fmt.Errorf("failed to query pivot table for many-to-many relation %s: %w", relation, err))
	}
	q.logQuery(pivotSQL, []any{parentID}, start)

	relatedIDs := make([]any, 0)
	for pivotRows.Next() {
		var id any
		if err := pivotRows.Scan(&id); err != nil {
			_ = pivotRows.Close()
			return q.failQueryAfterLog(pivotSQL, []any{parentID}, start, fmt.Errorf("failed to scan pivot key for many-to-many relation %s: %w", relation, err))
		}
		relatedIDs = append(relatedIDs, normalizeScanValue(id))
	}
	if err := pivotRows.Err(); err != nil {
		_ = pivotRows.Close()
		return q.failQueryAfterLog(pivotSQL, []any{parentID}, start, fmt.Errorf("error iterating pivot rows for many-to-many relation %s: %w", relation, err))
	}
	_ = pivotRows.Close()

	if len(relatedIDs) == 0 {
		field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		return nil
	}

	relationType := field.Type().Elem()
	if relationType.Kind() == reflect.Pointer {
		relationType = relationType.Elem()
	}
	relatedModel := reflect.New(relationType).Interface()
	relatedQuery := NewQuery(q.ctx, q.readConn(), q.driver, q.connection, q.dbConfig, q.log)
	relatedQuery = relatedQuery.Model(relatedModel).(*Query)
	relatedQuery.withRelations = nil
	relatedQuery = relatedQuery.Select("*").(*Query)

	if q.relationConstraints != nil {
		if constraint, ok := q.relationConstraints[relation]; ok {
			relatedQuery = constraint(relatedQuery).(*Query)
		}
	}
	relatedQuery = relatedQuery.applyScopes()
	prependManyToManyMembership(relatedQuery, cfg.RelatedKey, relatedIDs)

	builder := NewBuilder(relatedQuery)
	querySQL, args := builder.BuildSelect()

	ctx, cancel = q.timeoutContext()
	defer cancel()
	start = time.Now()
	rows, err := conn.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return q.failQuery(querySQL, args, start, fmt.Errorf("failed to query many-to-many relation %s: %w", relation, err))
	}
	q.logQuery(querySQL, args, start)
	defer func() { _ = rows.Close() }()

	columns, err := rows.Columns()
	if err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to get columns for many-to-many relation %s: %w", relation, err))
	}

	slice := reflect.MakeSlice(field.Type(), 0, 0)
	for rows.Next() {
		dest := reflect.New(relationType)
		destValue := dest.Elem()
		values := structScanDests(destValue, columns)
		if err := rows.Scan(values...); err != nil {
			return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("failed to scan row for many-to-many relation %s: %w", relation, err))
		}
		copyScanResults(destValue, columns, values)

		if field.Type().Elem().Kind() == reflect.Pointer {
			slice = reflect.Append(slice, dest)
		} else {
			slice = reflect.Append(slice, destValue)
		}
	}
	if err := rows.Err(); err != nil {
		return q.failQueryAfterLog(querySQL, args, start, fmt.Errorf("error iterating many-to-many relation %s rows: %w", relation, err))
	}

	field.Set(slice)
	return nil
}
