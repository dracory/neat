package query

import (
	"fmt"
	"reflect"
	"strings"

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
