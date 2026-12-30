package association

import "testing"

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
