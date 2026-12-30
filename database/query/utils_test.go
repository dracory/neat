package query

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
	"time"
)

func TestToCamelCase(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"snake_case", "SnakeCase"},
		{"user_name", "UserName"},
		{"id", "Id"},
		{"created_at", "CreatedAt"},
		{"multiple_words_here", "MultipleWordsHere"},
		{"", ""},
		{"single", "Single"},
		{"alreadyCamel", "Alreadycamel"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := toCamelCase(tt.input)
			if result != tt.expected {
				t.Errorf("toCamelCase(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestCamelToSnake(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"CamelCase", "camel_case"},
		{"UserName", "user_name"},
		{"ID", "id"},
		{"CreatedAt", "created_at"},
		{"MultipleWordsHere", "multiple_words_here"},
		{"", ""},
		{"Single", "single"},
		{"already_snake", "already_snake"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := camelToSnake(tt.input)
			if result != tt.expected {
				t.Errorf("camelToSnake(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestGetPrimaryKeyValue(t *testing.T) {
	type User struct {
		ID uint
	}
	type UserWithIntID struct {
		ID int
	}
	type UserWithLowerId struct {
		Id uint
	}
	type UserNoID struct {
		Name string
	}

	tests := []struct {
		name     string
		value    any
		expected int64
	}{
		{"uint ID", &User{ID: 42}, 42},
		{"int ID", &UserWithIntID{ID: 42}, 42},
		{"lowercase Id", &UserWithLowerId{Id: 42}, 42},
		{"no ID field", &UserNoID{Name: "test"}, 0},
		{"nil pointer", (*User)(nil), 0},
		{"non-struct", "string", 0},
		{"zero ID", &User{ID: 0}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getPrimaryKeyValue(tt.value)
			if result != tt.expected {
				t.Errorf("getPrimaryKeyValue(%v) = %d, want %d", tt.value, result, tt.expected)
			}
		})
	}
}

func TestSetModelPrimaryKey(t *testing.T) {
	type User struct {
		ID uint
	}
	type UserWithIntID struct {
		ID int
	}
	type UserWithLowerId struct {
		Id uint
	}
	type UserNoID struct {
		Name string
	}

	tests := []struct {
		name  string
		value any
		id    int64
	}{
		{"uint ID", &User{}, 42},
		{"int ID", &UserWithIntID{}, 42},
		{"lowercase Id", &UserWithLowerId{}, 42},
		{"no ID field", &UserNoID{}, 42},
		{"nil pointer", (*User)(nil), 42},
		{"non-struct", "string", 42},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setModelPrimaryKey(tt.value, tt.id)
			// Verify the ID was set if the struct has an ID field
			if u, ok := tt.value.(*User); ok && u != nil {
				if u.ID != uint(tt.id) {
					t.Errorf("Expected ID to be set to %d, got %d", tt.id, u.ID)
				}
			}
			if u, ok := tt.value.(*UserWithIntID); ok && u != nil {
				if u.ID != int(tt.id) {
					t.Errorf("Expected ID to be set to %d, got %d", tt.id, u.ID)
				}
			}
			if u, ok := tt.value.(*UserWithLowerId); ok && u != nil {
				if u.Id != uint(tt.id) {
					t.Errorf("Expected Id to be set to %d, got %d", tt.id, u.Id)
				}
			}
		})
	}
}

func TestStructFieldColumnName(t *testing.T) {
	type User struct {
		ID       int    `db:"id"`
		Name     string `db:"name"`
		Email    string `neat:"email"`
		Password string `gorm:"column:password"`
		NoTag    string
		Ignore   string `db:"-"`
	}

	tests := []struct {
		name     string
		field    reflect.StructField
		expected string
	}{
		{"db tag", reflect.TypeOf(User{}).Field(0), "id"},
		{"db tag name", reflect.TypeOf(User{}).Field(1), "name"},
		{"neat tag", reflect.TypeOf(User{}).Field(2), "email"},
		{"gorm column tag", reflect.TypeOf(User{}).Field(3), "password"},
		{"no tag", reflect.TypeOf(User{}).Field(4), "no_tag"},
		{"ignore tag", reflect.TypeOf(User{}).Field(5), "ignore"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := structFieldColumnName(tt.field)
			if result != tt.expected {
				t.Errorf("structFieldColumnName(%v) = %q, want %q", tt.field.Name, result, tt.expected)
			}
		})
	}
}

func TestGetColumnToIndexPath(t *testing.T) {
	type User struct {
		ID   int    `db:"id"`
		Name string `db:"name"`
	}

	type Embedded struct {
		Age int `db:"age"`
	}

	type UserWithEmbedded struct {
		User
		Embedded
	}

	t.Run("simple struct", func(t *testing.T) {
		result := getColumnToIndexPath(reflect.TypeOf(User{}))
		if len(result) != 2 {
			t.Errorf("Expected 2 columns, got %d", len(result))
		}
		if path, ok := result["id"]; !ok || len(path) != 1 || path[0] != 0 {
			t.Errorf("Expected id path to be [0], got %v", path)
		}
		if path, ok := result["name"]; !ok || len(path) != 1 || path[0] != 1 {
			t.Errorf("Expected name path to be [1], got %v", path)
		}
	})

	t.Run("embedded struct", func(t *testing.T) {
		result := getColumnToIndexPath(reflect.TypeOf(UserWithEmbedded{}))
		if len(result) != 3 {
			t.Errorf("Expected 3 columns, got %d", len(result))
		}
		// Check that embedded fields are included
		if _, ok := result["age"]; !ok {
			t.Error("Expected age field from embedded struct")
		}
	})
}

func TestGetColumnToIndexPathExplicitMappingsPrecedeFallbacks(t *testing.T) {
	type Row struct {
		ID       int `db:"legacy_id"`
		RecordID int `db:"id"`
		Name     int
	}

	paths := getColumnToIndexPath(reflect.TypeOf(Row{}))
	if path := paths["id"]; len(path) != 1 || path[0] != 1 {
		t.Fatalf("explicit id mapping did not win over fallback fields: %v", paths)
	}
	if _, ok := paths["legacy_id"]; !ok {
		t.Fatalf("explicit legacy_id mapping missing: %v", paths)
	}
}

func TestGetColumnToIndexPathSkipsDatabaseIgnoredAndUnexportedFields(t *testing.T) {
	type Row struct {
		ID        int `db:"id"`
		Transient int `db:"-"`
		private   int
	}
	_ = Row{private: 1}.private

	paths := getColumnToIndexPath(reflect.TypeOf(Row{}))
	if _, ok := paths["transient"]; ok {
		t.Fatalf("database-ignored field was mapped as a fallback column: %v", paths)
	}
	if _, ok := paths["private"]; ok {
		t.Fatalf("unexported field was mapped as a column: %v", paths)
	}
}

func TestStructScanDests(t *testing.T) {
	type User struct {
		ID   int    `db:"id"`
		Name string `db:"name"`
	}

	t.Run("simple struct", func(t *testing.T) {
		user := User{}
		columns := []string{"id", "name"}
		dests := structScanDests(reflect.ValueOf(&user).Elem(), columns)

		if len(dests) != 2 {
			t.Errorf("Expected 2 destinations, got %d", len(dests))
		}

		// Verify that destinations are nullable wrappers for non-pointer value types
		if dests[0] != nil {
			if _, ok := dests[0].(*sql.NullInt64); !ok {
				t.Errorf("Expected dests[0] to be *sql.NullInt64, got %T", dests[0])
			}
		}
		if dests[1] != nil {
			if _, ok := dests[1].(*sql.NullString); !ok {
				t.Errorf("Expected dests[1] to be *sql.NullString, got %T", dests[1])
			}
		}
	})

	t.Run("unknown column", func(t *testing.T) {
		user := User{}
		columns := []string{"id", "unknown_column"}
		dests := structScanDests(reflect.ValueOf(&user).Elem(), columns)

		if len(dests) != 2 {
			t.Errorf("Expected 2 destinations, got %d", len(dests))
		}

		// Unknown column should have a placeholder
		if dests[1] == nil {
			t.Error("Expected placeholder for unknown column")
		}
	})
}

func TestCopyScanResults(t *testing.T) {
	type User struct {
		ID   int    `db:"id"`
		Name string `db:"name"`
	}

	t.Run("copy results", func(t *testing.T) {
		user := User{}
		columns := []string{"id", "name"}
		dests := structScanDests(reflect.ValueOf(&user).Elem(), columns)

		// Simulate scan results using nullable wrappers
		if ni, ok := dests[0].(*sql.NullInt64); ok {
			ni.Int64 = 42
			ni.Valid = true
		}
		if ns, ok := dests[1].(*sql.NullString); ok {
			ns.String = "test"
			ns.Valid = true
		}

		copyScanResults(reflect.ValueOf(&user).Elem(), columns, dests)

		if user.ID != 42 {
			t.Errorf("Expected ID to be 42, got %d", user.ID)
		}
		if user.Name != "test" {
			t.Errorf("Expected Name to be 'test', got %s", user.Name)
		}
	})
}

// TestScanNamedTimeWrapperPopulatesInnerField reproduces Finding 1: a named
// struct field wrapping a single time.Time (mirrors orm.CreatedAt /
// orm.UpdatedAt). extractStructColumnNames (via unwrapTimeColumn) emits the
// inner column name "created_at" in the SELECT clause, so the scan path
// (getColumnToIndexPath -> structScanDests -> copyScanResults) must map that
// same column name back to the inner time.Time field. If it does not, the
// scanned value is discarded and the wrapper's time.Time stays at the Go
// zero value — the original bug the unwrapTimeColumn fix intended to fix.
func TestScanNamedTimeWrapperPopulatesInnerField(t *testing.T) {
	// Mirrors orm.CreatedAt: inner field named CreatedAt, no db/neat/gorm tag
	// (column name comes from CamelToSnake("CreatedAt") = "created_at").
	type CreatedAtWrapper struct {
		CreatedAt time.Time `json:"created_at"`
	}

	// Outer field has no db tag, mirroring userstore's
	// `CreatedAtField orm.CreatedAt`. getColumnToIndexPath therefore maps
	// the outer field name ("created_at_field"), NOT the inner column
	// ("created_at") that unwrapTimeColumn emits in the SELECT.
	type User struct {
		Name           string `db:"name"`
		CreatedAtField CreatedAtWrapper
	}

	user := User{}
	// Columns as emitted by extractStructColumnNames: "name", "created_at".
	columns := []string{"name", "created_at"}
	dests := structScanDests(reflect.ValueOf(&user).Elem(), columns)

	// Simulate the database scanning a row.
	if ns, ok := dests[0].(*sql.NullString); ok {
		ns.String = "Alice"
		ns.Valid = true
	}

	// "created_at" must map to a *sql.NullTime so the value lands in the
	// wrapper's inner time.Time field. If getColumnToIndexPath does not
	// recurse into the named wrapper, the dest is a *any placeholder and
	// the value is silently discarded.
	want := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	nt, ok := dests[1].(*sql.NullTime)
	if !ok {
		t.Fatalf("Expected dests[1] to be *sql.NullTime for column %q, got %T "+
			"(column is not mapped to the inner time.Time field)",
			columns[1], dests[1])
	}
	nt.Time = want
	nt.Valid = true

	copyScanResults(reflect.ValueOf(&user).Elem(), columns, dests)

	if user.CreatedAtField.CreatedAt != want {
		t.Errorf("Expected CreatedAtField.CreatedAt to be %v, got %v "+
			"(scanned value was discarded — column %q not mapped to inner field)",
			want, user.CreatedAtField.CreatedAt, columns[1])
	}
}

func TestApplyWhereConditions(t *testing.T) {
	t.Run("map attributes", func(t *testing.T) {
		q := NewQuery(context.TODO(), nil, nil, "", nil, nil)
		attrs := map[string]any{"name": "Alice", "age": 30}

		err := applyWhereConditions(q, attrs)
		if err != nil {
			t.Fatalf("applyWhereConditions failed: %v", err)
		}

		// Verify conditions were added
		if len(q.wheres) != 2 {
			t.Errorf("expected 2 where conditions, got %d", len(q.wheres))
		}
	})

	t.Run("struct attributes", func(t *testing.T) {
		q := NewQuery(context.TODO(), nil, nil, "", nil, nil)

		type User struct {
			Name string
			Age  int
			Zero int
		}

		user := User{Name: "Bob", Age: 25, Zero: 0}
		err := applyWhereConditions(q, user)
		if err != nil {
			t.Fatalf("applyWhereConditions failed: %v", err)
		}

		// Verify conditions were added (zero values should be skipped)
		if len(q.wheres) != 2 {
			t.Errorf("expected 2 where conditions (zero values skipped), got %d", len(q.wheres))
		}
	})

	t.Run("struct pointer", func(t *testing.T) {
		q := NewQuery(context.TODO(), nil, nil, "", nil, nil)

		type User struct {
			Name string
		}

		user := &User{Name: "Charlie"}
		err := applyWhereConditions(q, user)
		if err != nil {
			t.Fatalf("applyWhereConditions failed: %v", err)
		}

		if len(q.wheres) != 1 {
			t.Errorf("expected 1 where condition, got %d", len(q.wheres))
		}
	})
}

func TestApplyAttributes(t *testing.T) {
	t.Run("map to struct with db tag", func(t *testing.T) {
		type User struct {
			Name string `db:"name"`
			Age  int    `db:"age"`
		}

		user := User{}
		attrs := map[string]any{"name": "Alice", "age": 30}

		err := applyAttributes(&user, attrs)
		if err != nil {
			t.Fatalf("applyAttributes failed: %v", err)
		}

		if user.Name != "Alice" {
			t.Errorf("expected Name 'Alice', got %s", user.Name)
		}
		if user.Age != 30 {
			t.Errorf("expected Age 30, got %d", user.Age)
		}
	})

	t.Run("map to struct with case-insensitive matching", func(t *testing.T) {
		type User struct {
			Name string
			Age  int
		}

		user := User{}
		attrs := map[string]any{"NAME": "Bob", "AGE": 25}

		err := applyAttributes(&user, attrs)
		if err != nil {
			t.Fatalf("applyAttributes failed: %v", err)
		}

		if user.Name != "Bob" {
			t.Errorf("expected Name 'Bob', got %s", user.Name)
		}
		if user.Age != 25 {
			t.Errorf("expected Age 25, got %d", user.Age)
		}
	})

	t.Run("struct to struct", func(t *testing.T) {
		type User struct {
			Name string
			Age  int
		}

		dest := User{}
		src := User{Name: "Charlie", Age: 35}

		err := applyAttributes(&dest, src)
		if err != nil {
			t.Fatalf("applyAttributes failed: %v", err)
		}

		if dest.Name != "Charlie" {
			t.Errorf("expected Name 'Charlie', got %s", dest.Name)
		}
		if dest.Age != 35 {
			t.Errorf("expected Age 35, got %d", dest.Age)
		}
	})

	t.Run("struct pointer to struct", func(t *testing.T) {
		type User struct {
			Name string
		}

		dest := User{}
		src := &User{Name: "David"}

		err := applyAttributes(&dest, src)
		if err != nil {
			t.Fatalf("applyAttributes failed: %v", err)
		}

		if dest.Name != "David" {
			t.Errorf("expected Name 'David', got %s", dest.Name)
		}
	})
}

func TestGetPrimaryKeyValueAny(t *testing.T) {
	type User struct {
		ID uint
	}
	type UserWithStringID struct {
		ID string
	}
	type UserNoID struct {
		Name string
	}

	tests := []struct {
		name     string
		value    any
		expected any
		found    bool
	}{
		{"uint ID", &User{ID: 42}, int64(42), true},
		{"string ID", &UserWithStringID{ID: "abc123"}, "abc123", true},
		{"empty string ID", &UserWithStringID{ID: ""}, "", true},
		{"no ID field", &UserNoID{Name: "test"}, nil, false},
		{"nil pointer", (*User)(nil), nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, found := getPrimaryKeyValueAny(tt.value)
			if found != tt.found {
				t.Errorf("getPrimaryKeyValueAny(%v) found = %v, want %v", tt.value, found, tt.found)
			}
			if found && result != tt.expected {
				t.Errorf("getPrimaryKeyValueAny(%v) = %v, want %v", tt.value, result, tt.expected)
			}
		})
	}
}

func TestIsPrimaryKeyZero(t *testing.T) {
	type User struct {
		ID uint
	}
	type UserWithStringID struct {
		ID string
	}
	type UserNoID struct {
		Name string
	}

	tests := []struct {
		name     string
		value    any
		expected bool
	}{
		{"non-zero uint ID", &User{ID: 42}, false},
		{"zero uint ID", &User{ID: 0}, true},
		{"non-empty string ID", &UserWithStringID{ID: "abc123"}, false},
		{"empty string ID", &UserWithStringID{ID: ""}, true},
		{"no ID field", &UserNoID{Name: "test"}, true},
		{"nil pointer", (*User)(nil), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isPrimaryKeyZero(tt.value)
			if result != tt.expected {
				t.Errorf("isPrimaryKeyZero(%v) = %v, want %v", tt.value, result, tt.expected)
			}
		})
	}
}

func TestIsValidColumnReference(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		// Simple identifiers — should pass
		{"simple name", "name", true},
		{"simple with underscore", "user_name", true},
		{"single letter", "a", true},

		// Dotted identifiers — should pass (the whole point of this function)
		{"table.column", "users.name", true},
		{"table.column with underscore", "user_orders.total", true},
		{"alias.column", "u.name", true},

		// Injection attempts — should fail
		{"empty", "", false},
		{"only dot", ".", false},
		{"leading dot", ".name", false},
		{"trailing dot", "users.", false},
		{"double dot", "users..name", false},
		{"triple part", "schema.table.column", false},
		{"semicolon injection", "users.name; DROP TABLE users", false},
		{"comment injection", "users.name--", false},
		{"quote injection", "users.name' OR '1'='1", false},
		{"union injection", "users.name UNION SELECT 1", false},
		{"block comment", "users.name /* comment */", false},
		{"trailing space", "users.name ", false},
		{"leading space", " users.name", false},
		{"contains space in part", "users.na me", false},
		{"contains hyphen", "users.user-name", false},
		{"contains special char", "users.name@", false},
		{"starts with digit in first part", "1users.name", false},
		{"starts with digit in second part", "users.1name", false},
		{"contains parentheses", "users.COUNT(*)", false},
		{"contains comma", "users.name,users.email", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isValidColumnReference(tt.input)
			if result != tt.expected {
				t.Errorf("isValidColumnReference(%q) = %v, expected %v", tt.input, result, tt.expected)
			}
		})
	}
}

func TestIsStringIDModel(t *testing.T) {
	type User struct {
		ID uint
	}
	type Product struct {
		ID string
	}
	type NoID struct {
		Name string
	}

	if isStringIDModel(&User{ID: 1}) {
		t.Error("expected uint ID model to not be short ID model")
	}
	if !isStringIDModel(&Product{ID: "abc"}) {
		t.Error("expected string ID model to be short ID model")
	}
	if isStringIDModel(&NoID{Name: "test"}) {
		t.Error("expected model without ID to not be short ID model")
	}
	if !isStringIDModel([]Product{{ID: "abc"}}) {
		t.Error("expected slice of string-ID models to be short ID model")
	}
	if !isStringIDModel(map[string]any{"id": "01jexample", "name": "dynamic"}) {
		t.Error("expected dynamic map row with string id to be string ID model")
	}
	if isStringIDModel(map[string]any{"id": int64(7), "name": "dynamic"}) {
		t.Error("expected dynamic map row with numeric id to not be string ID model")
	}
	if isStringIDModel(map[string]any{"name": "dynamic"}) {
		t.Error("expected dynamic map row without id to not be string ID model")
	}
	if !isStringIDModel([]map[string]any{{"id": "01jexample"}}) {
		t.Error("expected slice of dynamic string-id map rows to be string ID model")
	}
}

func TestIsSimpleIdentifier(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		// Valid simple identifiers
		{"simple lowercase", "name", true},
		{"simple uppercase", "NAME", true},
		{"mixed case", "UserName", true},
		{"with underscore", "user_name", true},
		{"single letter", "a", true},
		{"single underscore", "_", true},
		{"multiple underscores", "user__name", true},
		{"with numbers", "user123", true},
		{"numbers after letters", "user123name", true},

		// Invalid identifiers
		{"empty string", "", false},
		{"starts with number", "123name", false},
		{"contains dot", "table.column", false},
		{"contains parentheses", "function()", false},
		{"contains opening paren", "func(", false},
		{"contains closing paren", "func)", false},
		{"contains space", "user name", false},
		{"contains hyphen", "user-name", false},
		{"contains special char", "user@name", false},
		{"starts with digit", "1name", false},
		{"only digits", "123", false},
		{"contains multiple dots", "table.schema.column", false},
		{"complex expression", "COUNT(*)", false},
		{"with comma", "user,name", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isSimpleIdentifier(tt.input)
			if result != tt.expected {
				t.Errorf("isSimpleIdentifier(%q) = %v, expected %v", tt.input, result, tt.expected)
			}
		})
	}
}
