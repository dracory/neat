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

// relationKeyValue reads a key from a struct using db/neat column naming conventions.
func relationKeyValue(v reflect.Value, key string) (any, error) {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("key model is not a struct")
	}

	for i := 0; i < v.NumField(); i++ {
		structField := v.Type().Field(i)
		if structField.Tag.Get("db") == key || structField.Tag.Get("neat") == key || structFieldColumnName(structField) == key {
			field := v.Field(i)
			if field.CanInterface() {
				return field.Interface(), nil
			}
		}
	}

	field := v.FieldByName(key)
	if field.IsValid() && field.CanInterface() {
		return field.Interface(), nil
	}
	pascalName := str.Of(key).Studly().String()
	field = v.FieldByName(pascalName)
	if field.IsValid() && field.CanInterface() {
		return field.Interface(), nil
	}
	if !strings.Contains(key, "_") {
		field = v.FieldByName(strings.ToUpper(key))
		if field.IsValid() && field.CanInterface() {
			return field.Interface(), nil
		}
	}
	if strings.HasSuffix(pascalName, "Id") {
		field = v.FieldByName(strings.TrimSuffix(pascalName, "Id") + "ID")
		if field.IsValid() && field.CanInterface() {
			return field.Interface(), nil
		}
	}

	return nil, fmt.Errorf("key field %s not found", key)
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
		q.wheres[0].query = "(" + q.wheres[0].query
		q.wheres[len(q.wheres)-1].query += ")"
	}
	membership := whereClause{
		_type: "and",
		query: fmt.Sprintf("%s IN (?)", NewBuilder(q).quoteIdentifier(column)),
		args:  []any{values},
	}
	q.wheres = append([]whereClause{membership}, q.wheres...)
}

// loadManyToManyRelation loads a many-to-many relationship through its pivot table.
func (q *Query) loadManyToManyRelation(v reflect.Value, field reflect.Value, relation string, cfg association.ManyToManyConfig, conn rowsQuerier) error {
	if err := validManyToManyIdentifiers(cfg); err != nil {
		return err
	}
	if conn == nil {
		return fmt.Errorf("database connection is nil")
	}

	parentID, err := relationKeyValue(v, cfg.LocalKey)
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
