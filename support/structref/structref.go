package structref

import (
	"reflect"
	"strings"
)

// FieldColumnMapping resolves a struct field's database column metadata.
// It returns the column name, whether that name came from an explicit tag,
// and whether a database tag explicitly ignores the field. JSON only supplies
// a column name; `json:"-"` is not a database ignore marker and falls back to
// the Go field name.
func FieldColumnMapping(f reflect.StructField) (column string, explicit bool, ignored bool) {
	for _, tag := range []string{"db", "neat", "gorm"} {
		if v := f.Tag.Get(tag); v != "" {
			if v == "-" {
				return "", false, true
			}
			parts := strings.SplitN(v, ";", 2)
			part := parts[0]
			if strings.HasPrefix(part, "column:") {
				return strings.TrimPrefix(part, "column:"), true, false
			}
			if tag == "db" || tag == "neat" {
				return part, true, false
			}
		}
	}

	if v := f.Tag.Get("json"); v != "" && v != "-" {
		name := v
		if idx := strings.Index(name, ","); idx >= 0 {
			name = name[:idx]
		}
		if name != "" && name != "-" {
			return name, true, false
		}
	}
	return CamelToSnake(f.Name), false, false
}

// FieldColumnName returns the column name for a struct field by checking
// db, neat, gorm, json tags (in that order of priority), then falling
// back to snake_case of the field name.
//
// This is the single source of truth for struct→column name resolution,
// shared by the query builder and the array source helper.
func FieldColumnName(f reflect.StructField) string {
	column, _, ignored := FieldColumnMapping(f)
	if ignored {
		// Preserve the historical fallback used by scan/update paths while
		// newer database-mapping consumers can inspect the ignored bit.
		return CamelToSnake(f.Name)
	}
	return column
}

// CamelToSnake converts CamelCase to snake_case.
func CamelToSnake(s string) string {
	var out []rune
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			// Don't add underscore if previous char is also uppercase (acronym handling)
			prev := s[i-1]
			if prev < 'A' || prev > 'Z' {
				out = append(out, '_')
			}
		}
		out = append(out, []rune(strings.ToLower(string(r)))...)
	}
	return string(out)
}
