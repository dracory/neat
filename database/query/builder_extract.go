package query

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"time"
)

const dateTimeLayout = "2006-01-02 15:04:05"

// driverValuerType is the reflect.Type of driver.Valuer, used to detect
// column types that control their own stored representation.
var driverValuerType = reflect.TypeOf((*driver.Valuer)(nil)).Elem()

// typeImplementsValuer reports whether t or *t implements driver.Valuer.
func typeImplementsValuer(t reflect.Type) bool {
	return t.Implements(driverValuerType) || reflect.PointerTo(t).Implements(driverValuerType)
}

// timeToDateTimeString converts a time.Time to a datetime string in
// "YYYY-MM-DD HH:MM:SS" format, expressed in loc. Sub-second precision is dropped.
func timeToDateTimeString(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(dateTimeLayout)
}

// normalizeTimeArg converts time bind arguments (time.Time, *time.Time,
// sql.NullTime) to the configured storage location (UTC by default, see
// DBConfig.TimeLocation), whatever the local timezone of the value.
//
// SQLite receives a plain "YYYY-MM-DD HH:MM:SS" string, because the
// modernc.org/sqlite driver would otherwise bind Go's String() output
// ("2026-10-03 05:42:45.8196471 +0100 BST m=+0.084328901"). Other drivers
// (MySQL, Oracle, PostgreSQL, SQL Server) bind native date/time types, so they
// receive the same instant as a time.Time in the storage location. Non-time
// values, nil pointers and invalid NullTime values are returned unchanged.
func (b *Builder) normalizeTimeArg(value any) any {
	var t time.Time
	switch v := value.(type) {
	case time.Time:
		t = v
	case *time.Time:
		if v == nil {
			return value
		}
		t = *v
	case sql.NullTime:
		if !v.Valid {
			return nil
		}
		t = v.Time
	default:
		return value
	}
	loc := b.query.timeLocation()
	if b.query.isSQLite() {
		return timeToDateTimeString(t, loc)
	}
	return t.In(loc)
}

// extractColumnsAndValues extracts column names and values from a struct, map, or slice.
func (b *Builder) extractColumnsAndValues(value any) ([]string, []any, error) {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	// Handle slice/array for bulk insert
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
		if v.Len() == 0 {
			return nil, []any{}, nil
		}

		var allColumns []string
		var allValues []any

		for i := 0; i < v.Len(); i++ {
			elem := v.Index(i).Interface()
			cols, vals, err := b.extractSingleColumnsAndValues(elem)
			if err != nil {
				return nil, nil, err
			}

			if i == 0 {
				allColumns = cols
			}
			allValues = append(allValues, vals...)
		}

		if allValues == nil {
			allValues = []any{}
		}
		return allColumns, allValues, nil
	}

	return b.extractSingleColumnsAndValues(value)
}

// extractSingleColumnsAndValues extracts column names and values from a single struct or map.
func (b *Builder) extractSingleColumnsAndValues(value any) ([]string, []any, error) {
	var columns []string
	var values []any

	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	// Handle map[string]any
	if v.Kind() == reflect.Map {
		// Sort keys for deterministic SQL generation
		keys := v.MapKeys()
		sortedKeys := make([]reflect.Value, len(keys))
		copy(sortedKeys, keys)
		// Sort by string key name
		for i := 0; i < len(sortedKeys); i++ {
			for j := i + 1; j < len(sortedKeys); j++ {
				if sortedKeys[i].String() > sortedKeys[j].String() {
					sortedKeys[i], sortedKeys[j] = sortedKeys[j], sortedKeys[i]
				}
			}
		}
		for _, key := range sortedKeys {
			value := v.MapIndex(key).Interface()
			// Skip zero time.Time values for MySQL to allow database DEFAULT CURRENT_TIMESTAMP
			if b.query.isMySQL() {
				if t, ok := value.(time.Time); ok && t.IsZero() {
					continue
				}
			}
			value = b.normalizeTimeArg(value)
			// Keep RawExpression as-is - it will be handled by the builder
			columns = append(columns, key.String())
			values = append(values, value)
		}
		if values == nil {
			values = []any{}
		}
		return columns, values, nil
	}

	// Handle struct using reflection
	if v.Kind() == reflect.Struct {
		cols, vals := b.extractStructColumnsAndValues(v)
		if vals == nil {
			vals = []any{}
		}
		return cols, vals, nil
	}

	return nil, []any{}, fmt.Errorf("unsupported value type for INSERT: %T", value)
}

func (b *Builder) extractStructColumnsAndValues(v reflect.Value) ([]string, []any) {
	var columns []string
	var values []any

	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		fieldValue := v.Field(i)
		if structFieldDatabaseIgnored(field) {
			continue
		}

		// Fields whose type implements driver.Valuer are always bound: the
		// driver calls Value() so the type decides the stored representation
		// (e.g. a nil map marshalling to "{}" instead of being dropped or NULL).
		// Checked before the anonymous-struct recursion so an embedded Valuer
		// type is bound as a single column rather than flattened.
		implementsValuer := typeImplementsValuer(fieldValue.Type())

		if field.Anonymous && fieldValue.Kind() == reflect.Struct && !implementsValuer {
			cols, vals := b.extractStructColumnsAndValues(fieldValue)
			columns = append(columns, cols...)
			values = append(values, vals...)
			continue
		}

		// Skip unexported fields
		if !fieldValue.CanInterface() {
			continue
		}

		// Get column name from tag or field name
		columnName := structFieldColumnName(field)
		if columnName == "" {
			continue
		}

		// Skip ID field if it's zero (auto-increment)
		if columnName == "id" && fieldValue.IsZero() {
			continue
		}

		// Handle named wrapper structs consisting solely of time.Time fields
		// (e.g., orm.CreatedAt, orm.UpdatedAt, orm.Timestamps). Extract each
		// inner field's column name and value so INSERTs include
		// created_at/updated_at. This mirrors unwrapTimeColumns in the
		// SELECT path so both paths agree on the same columns.
		if fieldValue.Kind() == reflect.Struct && fieldValue.Type() != reflect.TypeOf(time.Time{}) {
			if innerFields, ok := unwrapTimeFields(fieldValue.Type()); ok {
				for _, innerField := range innerFields {
					innerCol := structFieldColumnName(innerField)
					if innerCol == "" {
						continue
					}
					// Skip omitted columns
					innerOmitted := false
					for _, omit := range b.query.omitColumns {
						if omit == innerCol {
							innerOmitted = true
							break
						}
					}
					if innerOmitted {
						continue
					}
					innerVal := fieldValue.FieldByIndex(innerField.Index)
					// Skip zero time.Time for MySQL/Oracle/SQL Server (use DEFAULT)
					if innerVal.IsZero() && (b.query.isMySQL() || b.query.isOracle() || b.query.isSQLServer()) {
						continue
					}
					if innerVal.IsZero() {
						continue
					}
					columns = append(columns, innerCol)
					values = append(values, b.normalizeTimeArg(innerVal.Interface()))
				}
				continue
			}
		}

		// Skip slice/struct fields that are not handled as basic types
		if !implementsValuer &&
			(fieldValue.Kind() == reflect.Slice || fieldValue.Kind() == reflect.Struct || fieldValue.Kind() == reflect.Pointer) &&
			fieldValue.Type() != reflect.TypeOf(time.Time{}) {
			// Special case: if it's a pointer to a basic type, we might want it, but for associations we skip
			if fieldValue.Kind() == reflect.Pointer {
				if fieldValue.IsNil() {
					// For nil pointers, check if it's a pointer to a struct (association) or basic type
					// Skip nil struct pointers (associations), include nil basic type pointers as NULL
					elemType := fieldValue.Type().Elem()
					if elemType.Kind() == reflect.Struct {
						continue // Skip nil struct pointers (associations)
					}
					// Include nil basic type pointers as NULL
				} else {
					elem := fieldValue.Elem()
					if elem.Kind() == reflect.Struct && elem.Type() != reflect.TypeOf(time.Time{}) {
						continue // Skip non-nil struct pointers (associations)
					}
					// Include non-nil basic type pointers and *time.Time
				}
			} else if fieldValue.Kind() == reflect.Slice || fieldValue.Kind() == reflect.Struct {
				continue
			}
		}

		// Skip omitted columns
		omitted := false
		for _, omit := range b.query.omitColumns {
			if omit == columnName {
				omitted = true
				break
			}
		}
		if omitted {
			continue
		}

		// Skip zero values except for boolean, strings, pointers, integers, and floats
		// For deleted_at (nil pointer), we want to include it as NULL in INSERT
		// For other nil pointers (like Bio), also include as NULL
		// For strings, include empty strings as they are valid values
		// For integers and floats, include zero values as they are valid
		if !implementsValuer && fieldValue.IsZero() && fieldValue.Kind() != reflect.Bool && fieldValue.Kind() != reflect.Pointer && fieldValue.Kind() != reflect.String && fieldValue.Kind() != reflect.Int && fieldValue.Kind() != reflect.Int8 && fieldValue.Kind() != reflect.Int16 && fieldValue.Kind() != reflect.Int32 && fieldValue.Kind() != reflect.Int64 && fieldValue.Kind() != reflect.Uint && fieldValue.Kind() != reflect.Uint8 && fieldValue.Kind() != reflect.Uint16 && fieldValue.Kind() != reflect.Uint32 && fieldValue.Kind() != reflect.Uint64 && fieldValue.Kind() != reflect.Float32 && fieldValue.Kind() != reflect.Float64 {
			// For MySQL, skip zero time.Time values to use DEFAULT CURRENT_TIMESTAMP
			// For Oracle, also skip zero time.Time values to use DEFAULT CURRENT_TIMESTAMP
			// For SQL Server, also skip zero time.Time values to use DEFAULT GETDATE()
			// For other dialects, include zero time.Time values
			if b.query.isMySQL() || b.query.isOracle() || b.query.isSQLServer() {
				if fieldValue.Type() == reflect.TypeOf(time.Time{}) {
					continue
				}
			}
			// Skip other zero values (float, etc.)
			if fieldValue.Type() != reflect.TypeOf(time.Time{}) {
				continue
			}
		}

		columns = append(columns, columnName)
		values = append(values, b.normalizeTimeArg(fieldValue.Interface()))
	}
	if values == nil {
		values = []any{}
	}
	return columns, values
}

// extractColumnNames extracts column names from a struct without checking values.
// This is used for SELECT clause generation where we want all columns regardless of their values.
// extractFullyTaggedColumnNames returns the column list for an inferred
// model, but only when every scannable field has an explicit `db` tag.
// A partially-tagged (or untagged) struct returns nil so the caller falls
// back to SELECT * — untagged exported fields may be computed values or
// relation placeholders rather than real columns, and projecting them
// would reference non-existent columns. Fields tagged `db:"-"` and
// non-scannable kinds (relations, nested structs) are skipped.
func (b *Builder) extractFullyTaggedColumnNames(value any) []string {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	return b.extractFullyTaggedStructColumns(v)
}

func (b *Builder) extractFullyTaggedStructColumns(v reflect.Value) []string {
	var columns []string
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		fieldValue := v.Field(i)
		if structFieldDatabaseIgnored(field) {
			continue
		}

		if field.Anonymous && fieldValue.Kind() == reflect.Struct && !typeImplementsValuer(fieldValue.Type()) {
			inner := b.extractFullyTaggedStructColumns(fieldValue)
			if inner == nil {
				return nil
			}
			columns = append(columns, inner...)
			continue
		}
		if !fieldValue.CanInterface() {
			continue
		}

		// Non-scannable kinds are not columns (relations, nested structs);
		// skip them rather than disqualifying the projection.
		fieldType := field.Type
		if fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		isByteSlice := fieldType.Kind() == reflect.Slice && fieldType.Elem().Kind() == reflect.Uint8
		if !typeImplementsValuer(field.Type) &&
			(fieldType.Kind() == reflect.Slice || fieldType.Kind() == reflect.Struct) &&
			fieldType != reflect.TypeOf(time.Time{}) &&
			!isByteSlice {
			if fieldType.Kind() == reflect.Struct {
				if cols, ok := unwrapTimeColumns(fieldType); ok {
					columns = append(columns, cols...)
					continue
				}
			}
			continue
		}

		tag := field.Tag.Get("db")
		if tag == "-" {
			continue
		}
		if tag == "" {
			return nil
		}
		columns = append(columns, tag)
	}
	return columns
}

func (b *Builder) extractColumnNames(value any) []string {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}

	if v.Kind() != reflect.Struct {
		return nil
	}

	return b.extractStructColumnNames(v)
}

func (b *Builder) extractStructColumnNames(v reflect.Value) []string {
	var columns []string

	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		fieldValue := v.Field(i)
		if structFieldDatabaseIgnored(field) {
			continue
		}

		if field.Anonymous && fieldValue.Kind() == reflect.Struct && !typeImplementsValuer(fieldValue.Type()) {
			columns = append(columns, b.extractStructColumnNames(fieldValue)...)
			continue
		}

		// Skip unexported fields
		if !fieldValue.CanInterface() {
			continue
		}

		// Get column name from tag or field name
		columnName := structFieldColumnName(field)
		if columnName == "" {
			continue
		}

		// Skip slice/struct fields that are not handled as basic types
		// But allow pointers to basic types or time.Time
		fieldType := field.Type
		if fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}

		if !typeImplementsValuer(field.Type) &&
			(fieldType.Kind() == reflect.Slice || fieldType.Kind() == reflect.Struct) &&
			fieldType != reflect.TypeOf(time.Time{}) {
			// Handle wrapper structs consisting solely of time.Time fields
			// (e.g., orm.CreatedAt, orm.UpdatedAt, orm.Timestamps). These
			// are named struct fields whose inner fields hold the actual
			// timestamps. Extract the column names from the inner fields'
			// db/neat/gorm/json tags so the columns are included in the
			// SELECT clause.
			if fieldType.Kind() == reflect.Struct {
				if cols, ok := unwrapTimeColumns(fieldType); ok {
					columns = append(columns, cols...)
					continue
				}
			}
			continue
		}

		columns = append(columns, columnName)
	}

	return columns
}

// unwrapTimeFields checks if a struct type is a wrapper consisting solely
// of time.Time (or *time.Time) fields (e.g., orm.CreatedAt with one field,
// orm.Timestamps with two). If so, it returns all the inner StructFields
// and true. A struct with any non-time field is not considered a wrapper.
// This is the shared detection logic used by the SELECT path
// (unwrapTimeColumns), the scan path (getColumnToIndexPath), and the
// INSERT path (extractStructColumnsAndValues) so all three resolve the
// same column names and fields.
func unwrapTimeFields(t reflect.Type) ([]reflect.StructField, bool) {
	timeType := reflect.TypeOf(time.Time{})
	var timeFields []reflect.StructField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		// Reject unexported fields — the value cannot be set via
		// reflection during scanning, so emitting the column would
		// produce a SELECT column whose value is silently discarded.
		if !f.IsExported() {
			return nil, false
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft != timeType {
			return nil, false // not a pure time wrapper
		}
		timeFields = append(timeFields, f)
	}
	if len(timeFields) == 0 {
		return nil, false
	}
	return timeFields, true
}

// unwrapTimeColumns checks if a struct type is a wrapper consisting solely
// of time.Time (or *time.Time) fields (e.g., orm.CreatedAt, orm.UpdatedAt,
// orm.Timestamps). If so, it returns the DB column names derived from each
// inner field's db/neat/gorm/json tag or field name, and true. This allows
// named struct fields that wrap time.Time to be included in SELECT column
// extraction.
func unwrapTimeColumns(t reflect.Type) ([]string, bool) {
	timeFields, ok := unwrapTimeFields(t)
	if !ok {
		return nil, false
	}
	var cols []string
	for _, tf := range timeFields {
		col := structFieldColumnName(tf)
		if col == "" {
			continue
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return nil, false
	}
	return cols, true
}
