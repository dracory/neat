package association

import (
	"database/sql/driver"
	"reflect"
	"strings"

	"github.com/dracory/neat/support/str"
	"github.com/dracory/neat/support/structref"
)

// GetFieldByTagOrName exposes association key resolution for relation loaders.
func GetFieldByTagOrName(val reflect.Value, fieldName string) (reflect.Value, error) {
	return getFieldByTagOrName(val, fieldName)
}

// GetFieldByTagOrNameForDialect exposes dialect-aware association key resolution.
func GetFieldByTagOrNameForDialect(val reflect.Value, fieldName string, dialect string) (reflect.Value, error) {
	return getFieldByTagOrNameForDialect(val, fieldName, dialect)
}

// getFieldByTagOrName finds a field in a struct by explicit column tags first,
// then by field-name fallbacks. Explicit mappings win regardless of struct field
// order; ignored and inaccessible fields are never used as fallback keys.
func getFieldByTagOrName(val reflect.Value, fieldName string) (reflect.Value, error) {
	return getFieldByTagOrNameForDialect(val, fieldName, "")
}

func getFieldByTagOrNameForDialect(val reflect.Value, fieldName string, dialect string) (reflect.Value, error) {
	if val.Kind() == reflect.Pointer {
		val = val.Elem()
	}
	if val.Kind() != reflect.Struct {
		return reflect.Value{}, nil
	}

	fields := collectAssociationFields(val, 0, true)
	normalizedFieldName := normalizeAssociationKeyName(fieldName, dialect)
	// Prefer fields the row scanner can populate. Pointer-embedded struct fields
	// are considered only when no scan-recognized column mapping matches.
	for _, scanRecognized := range []bool{true, false} {
		for _, explicitPass := range []bool{true, false} {
			for _, candidate := range fields {
				if candidate.scanRecognized != scanRecognized {
					continue
				}
				column, explicit, ignored := structref.FieldColumnMapping(candidate.structField)
				if ignored || explicit != explicitPass {
					continue
				}
				if !explicit {
					column = structref.CamelToSnake(candidate.structField.Name)
				}
				if column == "" || !candidate.value.CanInterface() {
					continue
				}
				if normalizeAssociationKeyName(column, dialect) == normalizedFieldName {
					return candidate.value, nil
				}
			}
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

var associationDriverValuerType = reflect.TypeOf((*driver.Valuer)(nil)).Elem()

func associationTypeImplementsValuer(t reflect.Type) bool {
	return t.Implements(associationDriverValuerType) || reflect.PointerTo(t).Implements(associationDriverValuerType)
}

type associationFieldCandidate struct {
	value          reflect.Value
	structField    reflect.StructField
	scanRecognized bool
}

func collectAssociationFields(val reflect.Value, depth int, scanRecognized bool) []associationFieldCandidate {
	if depth > 8 || val.Kind() != reflect.Struct {
		return nil
	}
	var fields []associationFieldCandidate
	for i := 0; i < val.NumField(); i++ {
		structField := val.Type().Field(i)
		field := val.Field(i)
		if _, _, ignored := structref.FieldColumnMapping(structField); ignored {
			continue
		}
		if structField.Anonymous && !associationTypeImplementsValuer(structField.Type) {
			fieldType := structField.Type
			if fieldType.Kind() == reflect.Struct {
				fields = append(fields, collectAssociationFields(field, depth+1, scanRecognized)...)
				continue
			}
			if fieldType.Kind() == reflect.Pointer && fieldType.Elem().Kind() == reflect.Struct {
				if !field.IsNil() {
					fields = append(fields, collectAssociationFields(field.Elem(), depth+1, false)...)
				}
				continue
			}
		}
		fields = append(fields, associationFieldCandidate{value: field, structField: structField, scanRecognized: scanRecognized})
	}
	return fields
}

func normalizeAssociationKeyName(name string, dialect string) string {
	if dialect == "oracle" {
		return strings.ToUpper(name)
	}
	return name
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
	field := associationFieldByIndex(val, structField.Index)
	if !field.IsValid() || !field.CanInterface() {
		return reflect.Value{}
	}
	return field
}

func associationFieldByIndex(val reflect.Value, index []int) reflect.Value {
	field := val
	for _, i := range index {
		if field.Kind() == reflect.Pointer {
			if field.IsNil() {
				return reflect.Value{}
			}
			field = field.Elem()
		}
		if field.Kind() != reflect.Struct || i >= field.NumField() {
			return reflect.Value{}
		}
		field = field.Field(i)
	}
	return field
}
