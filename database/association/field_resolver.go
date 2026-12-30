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
		column, ignored := associationFieldColumnTag(structField)
		if ignored || column == "" {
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
		if _, ignored := associationFieldColumnTag(structField); ignored {
			continue
		}
		field := val.Field(i)
		if field.CanInterface() && structref.CamelToSnake(structField.Name) == fieldName {
			return field, nil
		}
	}

	if field := usableNamedField(val, fieldName); field.IsValid() {
		return field, nil
	}

	pascalCase := str.Of(fieldName).Studly().String()
	if field := usableNamedField(val, pascalCase); field.IsValid() {
		return field, nil
	}

	if !strings.Contains(fieldName, "_") {
		if field := usableNamedField(val, strings.ToUpper(fieldName)); field.IsValid() {
			return field, nil
		}
	}

	if strings.HasSuffix(pascalCase, "Id") {
		if field := usableNamedField(val, strings.TrimSuffix(pascalCase, "Id")+"ID"); field.IsValid() {
			return field, nil
		}
	}

	return reflect.Value{}, nil
}

func usableNamedField(val reflect.Value, name string) reflect.Value {
	structField, ok := val.Type().FieldByName(name)
	if !ok {
		return reflect.Value{}
	}
	if _, ignored := associationFieldColumnTag(structField); ignored {
		return reflect.Value{}
	}
	field := val.FieldByIndex(structField.Index)
	if !field.IsValid() || !field.CanInterface() {
		return reflect.Value{}
	}
	return field
}

func associationFieldColumnTag(field reflect.StructField) (column string, ignored bool) {
	for _, tag := range []string{"db", "neat", "gorm"} {
		raw := field.Tag.Get(tag)
		if raw == "" {
			continue
		}
		if raw == "-" {
			return "", true
		}
		part := strings.SplitN(raw, ";", 2)[0]
		if strings.HasPrefix(part, "column:") {
			return strings.TrimPrefix(part, "column:"), false
		}
		if tag == "db" || tag == "neat" {
			return part, false
		}
	}

	if raw := field.Tag.Get("json"); raw != "" {
		if raw == "-" {
			return "", true
		}
		name := strings.SplitN(raw, ",", 2)[0]
		if name == "-" {
			return "", true
		}
		if name != "" {
			return name, false
		}
	}
	return "", false
}
