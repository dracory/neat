package query

import (
	"database/sql"
	"reflect"
	"strings"
	"time"

	"github.com/dracory/neat/support/structref"
)

// toCamelCase converts snake_case to CamelCase
func toCamelCase(s string) string {
	parts := strings.Split(s, "_")
	for i := range parts {
		if len(parts[i]) > 0 {
			parts[i] = strings.ToUpper(parts[i][:1]) + strings.ToLower(parts[i][1:])
		}
	}
	return strings.Join(parts, "")
}

// getPrimaryKeyValue returns the primary key value (ID/Id) of a struct as int64, 0 if absent or zero.
func getPrimaryKeyValue(value any) int64 {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return 0
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return 0
	}
	for _, name := range []string{"ID", "Id"} {
		field := v.FieldByName(name)
		if !field.IsValid() {
			continue
		}
		switch field.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			u := field.Uint()
			if u > uint64(1<<63-1) {
				return 0 // Overflow, return 0
			}
			return int64(u)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return field.Int()
		}
	}
	return 0
}

// structFieldColumnName returns the column name for a struct field by checking
// db, neat, gorm tags (in that order), then falling back to a snake_case of the field name.
func structFieldColumnName(f reflect.StructField) string {
	return structref.FieldColumnName(f)
}

// camelToSnake converts CamelCase to snake_case.
func camelToSnake(s string) string {
	return structref.CamelToSnake(s)
}

func structFieldDatabaseIgnored(f reflect.StructField) bool {
	_, _, ignored := structref.FieldColumnMapping(f)
	return ignored
}

type columnPathCandidate struct {
	column   string
	path     []int
	explicit bool
}

func appendIndexPath(prefix []int, indexes ...int) []int {
	path := make([]int, 0, len(prefix)+len(indexes))
	path = append(path, prefix...)
	path = append(path, indexes...)
	return path
}

func collectColumnPathCandidates(t reflect.Type, prefix []int) []columnPathCandidate {
	var candidates []columnPathCandidate
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		path := appendIndexPath(prefix, i)
		if structFieldDatabaseIgnored(f) {
			continue
		}

		// Anonymous structs that implement driver.Valuer are bound/scanned as
		// single columns (see extractStructColumnsAndValues), not flattened.
		// Recurse before the exported check so exported fields promoted through
		// an unexported embedded type remain scannable.
		if f.Anonymous && f.Type.Kind() == reflect.Struct && !typeImplementsValuer(f.Type) {
			candidates = append(candidates, collectColumnPathCandidates(f.Type, path)...)
			continue
		}
		if !f.IsExported() {
			continue
		}

		// Handle named wrapper structs consisting solely of time.Time fields
		// (e.g., orm.CreatedAt, orm.UpdatedAt, orm.Timestamps). Map each
		// inner field's column name to a path through the wrapper so
		// scanned values reach the inner time.Time fields.
		fieldType := f.Type
		if fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		if fieldType.Kind() == reflect.Struct && fieldType != reflect.TypeOf(time.Time{}) {
			if innerFields, ok := unwrapTimeFields(fieldType); ok {
				for _, innerField := range innerFields {
					col, explicit, ignored := structref.FieldColumnMapping(innerField)
					if ignored || col == "" {
						continue
					}
					candidates = append(candidates, columnPathCandidate{
						column:   strings.ToLower(col),
						path:     appendIndexPath(path, innerField.Index...),
						explicit: explicit,
					})
				}
				continue
			}
		}

		col, explicit, ignored := structref.FieldColumnMapping(f)
		if ignored || col == "" {
			continue
		}
		candidates = append(candidates, columnPathCandidate{
			column:   strings.ToLower(col),
			path:     path,
			explicit: explicit,
		})
	}
	return candidates
}

func getColumnToIndexPath(t reflect.Type) map[string][]int {
	candidates := collectColumnPathCandidates(t, nil)
	m := make(map[string][]int)
	// Explicit column mappings win over inferred names regardless of field order.
	// Within each pass the first field wins, preserving the previous duplicate
	// resolution behavior.
	for _, explicitPass := range []bool{true, false} {
		for _, candidate := range candidates {
			if candidate.explicit != explicitPass {
				continue
			}
			if _, exists := m[candidate.column]; !exists {
				m[candidate.column] = candidate.path
			}
		}
	}
	return m
}

// nullableScanDest returns a nullable scan destination for a field type,
// so that NULL values from LEFT JOINs don't cause "converting NULL to T" errors.
// Returns nil if no nullable wrapper is needed (field is already a pointer or interface).
func nullableScanDest(fieldType reflect.Type) any {
	switch fieldType.Kind() {
	case reflect.String:
		return new(sql.NullString)
	case reflect.Bool:
		return new(sql.NullBool)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return new(sql.NullInt64)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return new(sql.NullInt64)
	case reflect.Float32, reflect.Float64:
		return new(sql.NullFloat64)
	}
	// time.Time
	if fieldType == reflect.TypeOf(time.Time{}) {
		return new(sql.NullTime)
	}
	return nil
}

// structScanDests builds a scan-destination slice aligned to columns.
// Each element is either a pointer to the matching struct field or a *any placeholder.
// Non-addressable fields and non-pointer value types use nullable wrappers so that
// NULL values from LEFT JOINs don't cause scan errors.
func structScanDests(v reflect.Value, columns []string) []any {
	colToPath := getColumnToIndexPath(v.Type())

	dests := make([]any, len(columns))
	for i, col := range columns {
		key := strings.ToLower(col)
		if path, ok := colToPath[key]; ok {
			field := v.FieldByIndex(path)
			if !field.CanInterface() {
				var placeholder any
				dests[i] = &placeholder
				continue
			}
			ft := field.Type()
			// Use nullable wrappers for non-pointer value types so NULL doesn't
			// cause "converting NULL to T is unsupported" scan errors.
			if ft.Kind() != reflect.Pointer && ft.Kind() != reflect.Interface {
				if nd := nullableScanDest(ft); nd != nil {
					dests[i] = nd
					continue
				}
			}
			if field.CanAddr() {
				dests[i] = field.Addr().Interface()
			} else {
				// allocate a temporary pointer of the field's type
				ptr := reflect.New(ft)
				dests[i] = ptr.Interface()
			}
		} else {
			var placeholder any
			dests[i] = &placeholder
		}
	}
	return dests
}

// copyScanResults copies values from nullable wrappers and non-addressable temporaries
// back into struct fields after scanning.
func copyScanResults(v reflect.Value, columns []string, dests []any) {
	colToPath := getColumnToIndexPath(v.Type())
	for i, col := range columns {
		key := strings.ToLower(col)
		path, ok := colToPath[key]
		if !ok {
			continue
		}
		field := v.FieldByIndex(path)
		if !field.CanSet() || !field.CanInterface() {
			continue
		}
		dest := dests[i]

		// Scanner/valuer fields are scanned directly into their final address.
		// Check that before nullable wrappers because sql.NullString is both a
		// scanner destination and the wrapper type used for plain strings.
		if field.CanAddr() && field.CanInterface() && reflect.ValueOf(dest) == reflect.ValueOf(field.Addr().Interface()) {
			continue
		}

		// Handle nullable wrappers produced by nullableScanDest
		switch d := dest.(type) {
		case *sql.NullString:
			if d.Valid {
				field.SetString(d.String)
			}
			continue
		case *sql.NullBool:
			if d.Valid {
				field.SetBool(d.Bool)
			}
			continue
		case *sql.NullInt64:
			if d.Valid {
				switch field.Kind() {
				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					field.SetInt(d.Int64)
				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					if d.Int64 >= 0 {
						field.SetUint(uint64(d.Int64))
					}
				}
			}
			continue
		case *sql.NullFloat64:
			if d.Valid {
				field.SetFloat(d.Float64)
			}
			continue
		case *sql.NullTime:
			if d.Valid {
				field.Set(reflect.ValueOf(d.Time))
			}
			continue
		}

		// For addressable fields that were scanned directly, nothing to do.
		if field.CanAddr() && field.CanInterface() && reflect.ValueOf(dest) == reflect.ValueOf(field.Addr().Interface()) {
			continue
		}

		// copy from the temporary pointer
		ptrVal := reflect.ValueOf(dest)
		if ptrVal.Kind() == reflect.Pointer && !ptrVal.IsNil() {
			val := ptrVal.Elem()
			if val.Type().AssignableTo(field.Type()) {
				field.Set(val)
			}
		}
	}
}

// setModelPrimaryKey sets the primary key field (ID or Id) on a struct model to the given value.
// Supports int64 for integer PKs and string for short-ID PKs.
func setModelPrimaryKey(value any, id any) {
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return
	}
	v = v.Elem()
	if v.Kind() != reflect.Struct {
		return
	}
	for _, name := range []string{"ID", "Id"} {
		field := v.FieldByName(name)
		if !field.IsValid() || !field.CanSet() {
			continue
		}
		switch field.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			if i, ok := id.(int64); ok && i >= 0 {
				field.SetUint(uint64(i))
			}
			return
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if i, ok := id.(int64); ok {
				field.SetInt(i)
			}
			return
		case reflect.String:
			if s, ok := id.(string); ok {
				field.SetString(s)
			}
			return
		}
	}
}

// getPrimaryKeyValueAny returns the primary key value (ID/Id) of a struct as any.
// Returns the value and true if found, or nil and false if absent.
func getPrimaryKeyValueAny(value any) (any, bool) {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	for _, name := range []string{"ID", "Id"} {
		field := v.FieldByName(name)
		if !field.IsValid() {
			continue
		}
		switch field.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			u := field.Uint()
			if u > uint64(1<<63-1) {
				return int64(0), true
			}
			return int64(u), true
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return field.Int(), true
		case reflect.String:
			return field.String(), true
		}
	}
	return nil, false
}

// isPrimaryKeyZero reports whether the primary key is unset.
// For integers: zero value; for strings: empty string.
func isPrimaryKeyZero(value any) bool {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return true
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return true
	}
	for _, name := range []string{"ID", "Id"} {
		field := v.FieldByName(name)
		if !field.IsValid() {
			continue
		}
		switch field.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return field.Uint() == 0
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return field.Int() == 0
		case reflect.String:
			return field.String() == ""
		}
	}
	return true
}

// isStringIDModel reports whether the value is a struct/map (or slice of
// structs/maps) with a string ID field, indicating it uses client-generated
// string IDs. Entity-store style writes pass dynamic map rows rather than
// typed models, so the map case must suppress database numeric-ID retrieval
// exactly like a string-ID struct does.
func isStringIDModel(value any) bool {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
		if v.Len() == 0 {
			return false
		}
		elem := v.Index(0)
		if elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		v = elem
	}
	if v.Kind() == reflect.Map {
		if v.Type().Key().Kind() != reflect.String {
			return false
		}
		for _, name := range []string{"id", "ID", "Id"} {
			value := v.MapIndex(reflect.ValueOf(name))
			if !value.IsValid() {
				continue
			}
			if value.Kind() == reflect.Interface {
				if value.IsNil() {
					return false
				}
				value = value.Elem()
			}
			return value.Kind() == reflect.String
		}
		return false
	}
	if v.Kind() != reflect.Struct {
		return false
	}
	for _, name := range []string{"ID", "Id"} {
		field := v.FieldByName(name)
		if !field.IsValid() {
			continue
		}
		if field.Kind() == reflect.String {
			return true
		}
	}
	return false
}

// applyWhereConditions applies attributes as WHERE conditions to a query.
func applyWhereConditions(q *Query, attributes any) error {
	// Handle map[string]any attributes
	if attrMap, ok := attributes.(map[string]any); ok {
		for key, value := range attrMap {
			q.Where(key+" = ?", value)
		}
		return nil
	}

	// Handle struct attributes
	attrValue := reflect.ValueOf(attributes)
	if attrValue.Kind() == reflect.Pointer {
		attrValue = attrValue.Elem()
	}

	if attrValue.Kind() == reflect.Struct {
		attrType := attrValue.Type()
		for i := 0; i < attrValue.NumField(); i++ {
			field := attrValue.Field(i)
			fieldType := attrType.Field(i)

			// Skip unexported fields and zero values
			if !field.CanInterface() || field.IsZero() {
				continue
			}

			// Use field name as column name
			columnName := fieldType.Name
			q.Where(columnName+" = ?", field.Interface())
		}
	}

	return nil
}

// applyConditions applies variadic conditions to a query using Where or
// applyWhereConditions depending on the condition type.
func applyConditions(q *Query, conds []any) {
	if len(conds) == 0 {
		return
	}

	if len(conds) == 1 {
		switch c := conds[0].(type) {
		case string:
			q.Where(c)
		case map[string]any:
			_ = applyWhereConditions(q, c)
		default:
			if isStructLike(c) {
				_ = applyWhereConditions(q, c)
			} else {
				q.Where(c)
			}
		}
		return
	}

	// Multiple arguments: if the first is a string, treat it as a query with
	// bound arguments; otherwise treat each argument as a separate condition.
	if s, ok := conds[0].(string); ok {
		q.Where(s, conds[1:]...)
		return
	}

	for _, c := range conds {
		applyConditions(q, []any{c})
	}
}

// isStructLike returns true if value is a struct or a pointer to a struct.
func isStructLike(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	return rv.Kind() == reflect.Struct
}

// applyAttributes applies attributes from a map or struct to a destination struct.
func applyAttributes(dest any, attributes any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() == reflect.Pointer {
		destValue = destValue.Elem()
	}

	// Handle map[string]any attributes
	if attrMap, ok := attributes.(map[string]any); ok {
		if destValue.Kind() == reflect.Struct {
			destType := destValue.Type()
			for key, value := range attrMap {
				// Try to find field by name (case-insensitive)
				var field reflect.Value
				for i := 0; i < destValue.NumField(); i++ {
					fieldType := destType.Field(i)
					// Check db tag first, then field name
					dbTag := fieldType.Tag.Get("db")
					if dbTag == key {
						field = destValue.Field(i)
						break
					}
					// Case-insensitive field name matching
					if strings.EqualFold(fieldType.Name, key) {
						field = destValue.Field(i)
						break
					}
				}

				if field.IsValid() && field.CanSet() {
					// Handle type conversion
					val := reflect.ValueOf(value)
					if val.Type().ConvertibleTo(field.Type()) {
						field.Set(val.Convert(field.Type()))
					} else if val.Type() == field.Type() {
						field.Set(val)
					}
				}
			}
		}
		return nil
	}

	// Handle struct attributes
	attrValue := reflect.ValueOf(attributes)
	if attrValue.Kind() == reflect.Pointer {
		attrValue = attrValue.Elem()
	}

	if attrValue.Kind() == reflect.Struct && destValue.Kind() == reflect.Struct {
		attrType := attrValue.Type()
		for i := 0; i < attrValue.NumField(); i++ {
			field := attrValue.Field(i)
			fieldType := attrType.Field(i)

			// Skip unexported fields
			if !field.CanInterface() {
				continue
			}

			// Try to find matching field in destination by name
			destField := destValue.FieldByName(fieldType.Name)
			if destField.IsValid() && destField.CanSet() {
				// Handle type conversion
				if field.Type().ConvertibleTo(destField.Type()) {
					destField.Set(field.Convert(destField.Type()))
				} else if field.Type() == destField.Type() {
					destField.Set(field)
				}
			}
		}
	}

	return nil
}

// isTableIdentifier checks if a string is a valid table identifier.
// Unlike isSimpleIdentifier it does NOT reject SQL keywords: table names
// are always emitted through quoteIdentifier, so a reserved word like
// "group" is safely quoted ("group" / `group`) and cannot break out of
// its identifier position. Returns false for:
// - Identifiers with dots (schema.table)
// - Identifiers with parentheses (function calls / subqueries)
// - Identifiers starting with numbers
// - Empty strings
// - Identifiers containing characters outside [A-Za-z0-9_]
func isTableIdentifier(s string) bool {
	if s == "" {
		return false
	}

	// Check for dots (schema.table) or parentheses (function calls)
	if strings.Contains(s, ".") || strings.Contains(s, "(") || strings.Contains(s, ")") {
		return false
	}

	// Check if starts with a number
	if s[0] >= '0' && s[0] <= '9' {
		return false
	}

	// Check if contains only valid identifier characters
	for _, r := range s {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		isUnderscore := r == '_'
		if !isLetter && !isDigit && !isUnderscore {
			return false
		}
	}

	return true
}

// isSimpleIdentifier checks if a string is a simple column identifier
// that can be safely quoted. Returns false for:
// - Identifiers with dots (table.column)
// - Identifiers with parentheses (function calls)
// - Identifiers starting with numbers
// - Empty strings
// - SQL keywords (to prevent injection attempts)
func isSimpleIdentifier(s string) bool {
	if !isTableIdentifier(s) {
		return false
	}

	// Reject SQL keywords to prevent injection attempts
	// This is especially important for Oracle ID retrieval where table names
	// are extracted from SQL strings and used in subsequent queries
	upperS := strings.ToUpper(s)
	sqlKeywords := []string{
		"SELECT", "INSERT", "UPDATE", "DELETE", "DROP", "CREATE",
		"ALTER", "TRUNCATE", "REPLACE", "MERGE", "UNION", "EXCEPT",
		"INTERSECT", "WHERE", "FROM", "JOIN", "INNER", "OUTER",
		"LEFT", "RIGHT", "FULL", "CROSS", "ON", "USING", "AND",
		"OR", "NOT", "IN", "EXISTS", "BETWEEN", "LIKE", "IS",
		"NULL", "TRUE", "FALSE", "CASE", "WHEN", "THEN", "ELSE",
		"END", "GROUP", "HAVING", "ORDER", "BY", "LIMIT", "OFFSET",
		"DISTINCT", "ALL", "AS", "TABLE", "VIEW", "INDEX", "TRIGGER",
		"PROCEDURE", "FUNCTION", "DATABASE", "SCHEMA", "GRANT", "REVOKE",
		"EXEC", "EXECUTE", "DUAL", "SYSDATE", "SYSTIMESTAMP",
	}

	for _, keyword := range sqlKeywords {
		if upperS == keyword {
			return false
		}
	}

	return true
}

// isValidColumnReference checks if a string is a valid column reference,
// allowing dotted notation like "table.column" for use in ORDER BY and
// GROUP BY clauses. Each dot-separated part must be a table identifier.
// At most one dot is allowed (exactly two parts).
//
// SQL keywords are allowed per part ("group", "order", "orders.group"):
// every emission site quotes the reference via quoteIdentifier, so a
// reserved word cannot break out of its identifier position.
//
// This is used by OrderBy, OrderByDesc, and Group where table-qualified
// column names are legitimate. isSimpleIdentifier is kept strict (no dots)
// for table names, savepoint names, and other contexts where dots would
// be a SQL injection vector.
func isValidColumnReference(s string) bool {
	if s == "" {
		return false
	}
	parts := strings.Split(s, ".")
	// At most one dot → exactly two parts
	if len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if !isTableIdentifier(part) {
			return false
		}
	}
	return true
}

// isSafelyPreQuoted reports whether s is a complete quoted identifier —
// wrapped in matching quote characters whose inner text holds
// no unescaped quote characters. quoteChar is the dialect's identifier
// quote character ('"' for most dialects, '`' for MySQL): a token quoted
// with a different character is not an identifier on that dialect — on
// MySQL a "..." token is a string literal, not an identifier. Inner
// quote characters are only allowed as doubled escapes ("" or “).
// Backslashes are rejected outright: on MySQL in its default mode a
// backslash escapes the next character inside a double-quoted literal,
// so `"\""` ends the literal early and the rest becomes raw SQL.
// A string that merely starts and ends with a quote character, like
// `"a" = 1, "b"`, is not a quoted identifier and must never pass
// through to SQL unmodified.
func isSafelyPreQuoted(s string, quoteChar byte) bool {
	if len(s) < 2 {
		return false
	}
	if s[0] != quoteChar {
		return false
	}
	if s[len(s)-1] != quoteChar {
		return false
	}
	inner := s[1 : len(s)-1]
	if strings.IndexByte(inner, '\\') != -1 {
		return false
	}
	// Remove every doubled escape; no quote character may remain.
	doubled := string([]byte{quoteChar, quoteChar})
	return !strings.Contains(strings.ReplaceAll(inner, doubled, ""), string(quoteChar))
}

// isQuotableColumn reports whether col is a column name that
// quoteIdentifier can safely emit: either a plain (optionally dotted)
// column reference or a fully pre-quoted identifier — including the
// per-part quoted "a"."b" form — using the dialect's quote character.
// Crafted fragments that merely start and end with a quote character,
// such as `"a" = 1, "b"`, are rejected.
func isQuotableColumn(col string, quoteChar byte) bool {
	if isValidColumnReference(col) || isSafelyPreQuoted(col, quoteChar) {
		return true
	}
	if !strings.Contains(col, ".") {
		return false
	}
	for _, part := range strings.Split(col, ".") {
		if !isTableIdentifier(part) && !isSafelyPreQuoted(part, quoteChar) {
			return false
		}
	}
	return true
}

// isValidOrderExpression checks if a string is safe to use in an ORDER BY
// clause. It accepts either a valid column reference ("name", "users.name")
// or a function call whose name is an identifier and whose arguments are a
// comma-separated list of column references, "*", numeric literals, or
// single-quoted string literals (e.g. "LENGTH(name)", "COUNT(*)",
// "COALESCE(name, 'x')"). Anything else — semicolons, comments, nested
// quotes, arbitrary text — is rejected to prevent SQL injection.
func isValidOrderExpression(s string) bool {
	if isValidColumnReference(s) {
		return true
	}
	open := strings.Index(s, "(")
	if open <= 0 || !strings.HasSuffix(s, ")") {
		return false
	}
	if !isTableIdentifier(s[:open]) {
		return false
	}
	args := s[open+1 : len(s)-1]
	if strings.TrimSpace(args) == "" {
		return true
	}
	for _, arg := range strings.Split(args, ",") {
		arg = strings.TrimSpace(arg)
		if arg == "*" || isValidColumnReference(arg) || isNumericLiteral(arg) || isStringLiteral(arg) {
			continue
		}
		return false
	}
	return true
}

// isSingleValueCondition checks whether a where clause string is a simple
// "operand OP ?" condition safe to pair with exactly one bound value: the
// operand must be a column reference or a simple function expression (see
// isValidOrderExpression), the operator a comparison from a fixed whitelist,
// and the bound value the trailing ?. "IN (?)" and "NOT IN (?)" are accepted
// by unwrapping the parenthesized placeholder. Anything else — boolean
// combinations, subqueries, comments, missing placeholders — is rejected so a
// caller passing untrusted input to Where(field, value) cannot smuggle raw
// SQL through the column-shorthand signature.
func isSingleValueCondition(s string) bool {
	trimmed := strings.TrimSpace(s)

	// Unwrap a trailing parenthesized placeholder: "x IN (?)" -> "x IN ?".
	if strings.HasSuffix(trimmed, ")") {
		openIdx := strings.LastIndex(trimmed, "(")
		if openIdx < 0 || trimmed[openIdx+1:len(trimmed)-1] != "?" {
			return false
		}
		trimmed = strings.TrimSpace(trimmed[:openIdx]) + "?"
	}

	if !strings.HasSuffix(trimmed, "?") {
		return false
	}
	head := strings.TrimSpace(trimmed[:len(trimmed)-1])
	if head == "" {
		return false
	}

	// Longest operators first so e.g. ">=" claims its span before ">".
	operators := []string{" NOT IN", " NOT LIKE", " IS NOT", " IN", " LIKE", " IS",
		"!=", "<>", ">=", "<=", "=", ">", "<"}
	upperHead := strings.ToUpper(head)
	for _, op := range operators {
		if strings.HasSuffix(upperHead, op) {
			operand := strings.TrimSpace(head[:len(head)-len(op)])
			return isValidOrderExpression(operand)
		}
	}
	return false
}

// isNumericLiteral reports whether s consists only of digits, an optional
// leading sign, and at most one decimal point.
func isNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	dots := 0
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r == '.':
			dots++
			if dots > 1 {
				return false
			}
		case (r == '+' || r == '-') && i == 0:
		default:
			return false
		}
	}
	return true
}

// isStringLiteral reports whether s is a simple single-quoted literal with
// no embedded quote or escape characters (no escaping support). Backslashes
// are rejected because MySQL treats them as escapes inside string literals:
// a literal like '\' escapes its own closing quote, turning text the
// checker saw as a separate argument into live SQL.
func isStringLiteral(s string) bool {
	return len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' &&
		!strings.ContainsAny(s[1:len(s)-1], "'\\")
}

// normalizeScanValue converts []byte to string.
func normalizeScanValue(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}
