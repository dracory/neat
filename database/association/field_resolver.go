package association

import (
	"reflect"
	"strings"

	"github.com/dracory/neat/support/str"
	"github.com/dracory/neat/support/structref"
)

// GetFieldByTagOrName exposes association key resolution for relation loaders.
func GetFieldByTagOrName(val reflect.Value, fieldName string) (reflect.Value, error) {
	return getFieldByTagOrName(val, fieldName)
}

// getFieldByTagOrName finds a field in a struct by explicit column tags first,
// then by field-name fallbacks. Explicit mappings win regardless of struct field
// order; ignored and inaccessible fields are never used as fallback keys.
func getFieldByTagOrName(val reflect.Value, fieldName string) (reflect.Value, error) {
	if val.Kind() == reflect.Pointer {
		val = val.Elem()
	}
	if val.Kind() != reflect.Struct {
		return reflect.Value{}, nil
	}

	for i := 0; i < val.NumField(); i++ {
		structField := val.Type().Field(i)
		column, explicit, ignored := structref.FieldColumnMapping(structField)
		if ignored || !explicit || column == "" {
			continue
		}
		field := val.Field(i)
		if column == fieldName && field.CanInterface() {
			return field, nil
		}
	}

	// Compare fallback column names only after all explicit tags had a chance
	// to match. This prevents a transient ID field from shadowing a later
	// RecordID `db:"id"` mapping.
	for i := 0; i < val.NumField(); i++ {
		structField := val.Type().Field(i)
		_, explicit, ignored := structref.FieldColumnMapping(structField)
		if ignored || explicit {
			continue
		}
		field := val.Field(i)
		if field.CanInterface() && structref.CamelToSnake(structField.Name) == fieldName {
			return field, nil
		}
	}

	if field := usableNamedField(val, fieldName, true); field.IsValid() {
		return field, nil
	}

	pascalCase := str.Of(fieldName).Studly().String()
	if field := usableNamedField(val, pascalCase, false); field.IsValid() {
		return field, nil
	}

	if !strings.Contains(fieldName, "_") {
		if field := usableNamedField(val, strings.ToUpper(fieldName), false); field.IsValid() {
			return field, nil
		}
	}

	if strings.HasSuffix(pascalCase, "Id") {
		if field := usableNamedField(val, strings.TrimSuffix(pascalCase, "Id")+"ID", false); field.IsValid() {
			return field, nil
		}
	}

	return reflect.Value{}, nil
}

func usableNamedField(val reflect.Value, name string, allowExplicit bool) reflect.Value {
	structField, ok := val.Type().FieldByName(name)
	if !ok {
		return reflect.Value{}
	}
	_, explicit, ignored := structref.FieldColumnMapping(structField)
	if ignored || (explicit && !allowExplicit) {
		return reflect.Value{}
	}
	field := val.FieldByIndex(structField.Index)
	if !field.IsValid() || !field.CanInterface() {
		return reflect.Value{}
	}
	return field
}
