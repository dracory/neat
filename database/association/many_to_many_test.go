package association

import (
	"reflect"
	"strings"
	"testing"

	neatdriver "github.com/dracory/neat/database/driver"
)

func TestParseManyToManyTag(t *testing.T) {
	cfg, ok := ParseManyToManyTag("many_to_many:user_roles;foreignPivotKey:account_uuid;relatedPivotKey:group_uuid;localKey:uuid;relatedKey:uuid;timestamps:true")
	if !ok {
		t.Fatal("Expected many-to-many tag to parse")
	}
	if cfg.PivotTable != "user_roles" {
		t.Errorf("Expected pivot table user_roles, got %q", cfg.PivotTable)
	}
	if cfg.ForeignPivotKey != "account_uuid" {
		t.Errorf("Expected foreign pivot key account_uuid, got %q", cfg.ForeignPivotKey)
	}
	if cfg.RelatedPivotKey != "group_uuid" {
		t.Errorf("Expected related pivot key group_uuid, got %q", cfg.RelatedPivotKey)
	}
	if cfg.LocalKey != "uuid" || cfg.RelatedKey != "uuid" {
		t.Errorf("Unexpected keys: local=%q related=%q", cfg.LocalKey, cfg.RelatedKey)
	}
	if !cfg.Timestamps {
		t.Error("Expected timestamps to be enabled")
	}
}

func TestParseManyToManyTagRejectsOrdinaryColumnTag(t *testing.T) {
	if _, ok := ParseManyToManyTag("roles"); ok {
		t.Error("Expected ordinary column tag not to parse as many-to-many")
	}
	if _, ok := ParseManyToManyTag("many_to_many"); ok {
		t.Error("Expected bare many_to_many column tag not to parse as a relation")
	}
}

func TestManyToManyDefaults(t *testing.T) {
	type Role struct {
		ID uint `db:"id"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Roles []Role `db:"-"`
	}

	manyToMany := NewManyToMany(nil, &User{ID: 1}, "Roles", "", "", "", "", "")
	if manyToMany.PivotTable() != "user_roles" {
		t.Errorf("Expected inferred pivot table user_roles, got %q", manyToMany.PivotTable())
	}
	if manyToMany.ForeignPivotKey() != "user_id" {
		t.Errorf("Expected inferred foreign pivot key user_id, got %q", manyToMany.ForeignPivotKey())
	}
	if manyToMany.RelatedPivotKey() != "role_id" {
		t.Errorf("Expected inferred related pivot key role_id, got %q", manyToMany.RelatedPivotKey())
	}
}

func TestManyToManyExpandVariadicValues(t *testing.T) {
	expanded := expandVariadicValues([]any{[]uint{1, 2, 3}})
	if len(expanded) != 3 || expanded[0] != uint(1) || expanded[2] != uint(3) {
		t.Errorf("Unexpected expanded values: %#v", expanded)
	}

	scalar := expandVariadicValues([]any{[]byte("abc")})
	if len(scalar) != 1 {
		t.Errorf("Expected []byte to remain scalar, got %#v", scalar)
	}
}

func TestManyToManyKeyIdentityNumericTypes(t *testing.T) {
	if keyIdentity(uint(2)) != keyIdentity(int64(2)) {
		t.Error("Expected numeric key identity to match across integer types")
	}
	if keyIdentity("2") == keyIdentity(int64(2)) {
		t.Error("Expected string and numeric key identities to differ")
	}
}

func TestContainsSQLBooleanOr(t *testing.T) {
	tests := []struct {
		condition string
		expected  bool
	}{
		{"name = ?", false},
		{"name = ? OR type = ?", true},
		{"name = ? or type = ?", true},
		{"name = 'x or y'", false},
		{`"or" = ?`, false},
		{"name = ? /* OR */", false},
		{"name = ? -- OR\n", false},
	}
	for _, tt := range tests {
		if actual := containsSQLBooleanOr(tt.condition); actual != tt.expected {
			t.Errorf("containsSQLBooleanOr(%q) = %v, expected %v", tt.condition, actual, tt.expected)
		}
	}
}

func TestBuildParentLockSQL(t *testing.T) {
	tests := []struct {
		dialect     string
		placeholder string
		expected    string
	}{
		{"sqlserver", "@p1", `SELECT "id" FROM "users" WITH (UPDLOCK, HOLDLOCK) WHERE "id" = @p1`},
		{"postgres", "$1", `SELECT "id" FROM "users" WHERE "id" = $1 FOR UPDATE`},
		{"mysql", "?", "SELECT `id` FROM `users` WHERE `id` = ? FOR UPDATE"},
		{"oracle", ":1", `SELECT "ID" FROM "USERS" WHERE "ID" = :1 FOR UPDATE`},
	}
	for _, tt := range tests {
		actual, err := buildParentLockSQL("users", "id", tt.dialect, tt.placeholder)
		if err != nil {
			t.Fatalf("buildParentLockSQL(%s) failed: %v", tt.dialect, err)
		}
		if actual != tt.expected {
			t.Errorf("buildParentLockSQL(%s) = %q, expected %q", tt.dialect, actual, tt.expected)
		}
	}
}

func TestBuildDetachExceptSQLChunksOracleInLists(t *testing.T) {
	desired := make([]any, 1001)
	for i := range desired {
		desired[i] = i + 1
	}
	sql, args := buildDetachExceptSQL("oracle", "user_roles", "user_id", "role_id", 1, desired, neatdriver.GetPlaceholderFunc("oracle"))
	if len(args) != 1002 {
		t.Fatalf("Expected 1002 args including parent key, got %d", len(args))
	}
	if strings.Count(sql, "NOT IN") != 2 {
		t.Fatalf("Expected Oracle IN list to be split into two groups, got %q", sql[:200])
	}
	if !strings.Contains(sql, ":1001") || !strings.Contains(sql, ":1002") {
		t.Fatalf("Expected numbered Oracle placeholders through :1002, got suffix %q", sql[len(sql)-120:])
	}
}

func TestBuildPositiveInChunksSQL(t *testing.T) {
	values := make([]any, 1001)
	for i := range values {
		values[i] = i + 1
	}
	sql, args := buildPositiveInChunksSQL("role_id", "oracle", values, 1000)
	if len(args) != 1001 {
		t.Fatalf("Expected 1001 args, got %d", len(args))
	}
	if strings.Count(sql, " IN ") != 2 || !strings.Contains(sql, " OR ") {
		t.Fatalf("Expected two ORed positive IN chunks, got %q", sql[:160])
	}
	if !strings.Contains(sql, `"ROLE_ID"`) {
		t.Fatalf("Expected Oracle membership column to use normalized uppercase quoting, got %q", sql[:80])
	}
}

func TestBuildParentLockSQLQuotesCustomTableName(t *testing.T) {
	sql, err := buildParentLockSQL("user-accounts", "id", "postgres", "$1")
	if err != nil {
		t.Fatalf("buildParentLockSQL rejected a custom table name: %v", err)
	}
	expected := `SELECT "id" FROM "user-accounts" WHERE "id" = $1 FOR UPDATE`
	if sql != expected {
		t.Fatalf("Unexpected custom table lock SQL: got %q, expected %q", sql, expected)
	}
}

func TestAssociationKeyResolverIgnoresRenamedAndJSONHiddenFallbacks(t *testing.T) {
	type renamedKeyModel struct {
		ID uint `db:"legacy_id"`
		Id uint
	}
	renamed := renamedKeyModel{ID: 7, Id: 12}
	field, _ := getFieldByTagOrName(reflect.ValueOf(&renamed).Elem(), "id")
	if !field.IsValid() || field.Uint() != 12 {
		t.Fatalf("renamed explicit field shadowed the real id key; valid=%v value=%v", field.IsValid(), field)
	}

	type onlyRenamedKeyModel struct {
		ID uint `db:"legacy_id"`
	}
	onlyRenamed := onlyRenamedKeyModel{ID: 7}
	if field, _ := getFieldByTagOrName(reflect.ValueOf(&onlyRenamed).Elem(), "id"); field.IsValid() {
		t.Fatalf("renamed explicit field resolved as id through a derived alias")
	}

	type jsonHiddenKeyModel struct {
		ID uint `json:"-"`
	}
	hidden := jsonHiddenKeyModel{ID: 12}
	field, _ = getFieldByTagOrName(reflect.ValueOf(&hidden).Elem(), "id")
	if !field.IsValid() || field.Uint() != 12 {
		t.Fatalf("json-hidden key did not resolve by database field name; valid=%v value=%v", field.IsValid(), field)
	}
}

func TestAssociationKeyResolverNormalizesOracleIdentifiers(t *testing.T) {
	type oracleKeyModel struct {
		ID uint `db:"ID"`
	}
	model := oracleKeyModel{ID: 12}
	field, _ := getFieldByTagOrNameForDialect(reflect.ValueOf(&model).Elem(), "id", "oracle")
	if !field.IsValid() || field.Uint() != 12 {
		t.Fatalf("Oracle uppercase key tag did not resolve default lowercase key; valid=%v value=%v", field.IsValid(), field)
	}
}
