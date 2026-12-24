package query

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
	dbdriver "github.com/dracory/neat/database/driver"
)

func countQuestionMarkPlaceholders(sqlText string) int {
	_, nextIndex := replaceQuestionMarkPlaceholders(sqlText, func(int) string { return "?" }, 1, "sqlite")
	return nextIndex - 1
}

func TestReplaceQuestionMarkPlaceholders(t *testing.T) {
	placeholder := func(n int) string { return "$" + strconv.Itoa(n) }
	tests := []struct {
		name      string
		dialect   string
		input     string
		expected  string
		nextIndex int
	}{
		{name: "simple placeholder", input: "id = ?", expected: "id = $1", nextIndex: 2},
		{name: "single quoted literal", input: "note = '?' AND id = ?", expected: "note = '?' AND id = $1", nextIndex: 2},
		{name: "postgres escape string", input: `note = E'it\'s ?' AND id = ?`, expected: `note = E'it\'s ?' AND id = $1`, nextIndex: 2},
		{name: "doubled single quote", input: "note = 'it''s ?' AND id = ?", expected: "note = 'it''s ?' AND id = $1", nextIndex: 2},
		{name: "quoted identifier", input: `"?" = ?`, expected: `"?" = $1`, nextIndex: 2},
		{name: "line comment", input: "-- ?\nid = ?", expected: "-- ?\nid = $1", nextIndex: 2},
		{name: "block comment", input: "/* ? */ id = ?", expected: "/* ? */ id = $1", nextIndex: 2},
		{name: "dollar quoted literal", input: "note = $$?$$ AND id = ?", expected: "note = $$?$$ AND id = $1", nextIndex: 2},
		{name: "tagged dollar quoted literal", input: "note = $tag$?$tag$ AND id = ?", expected: "note = $tag$?$tag$ AND id = $1", nextIndex: 2},
		{name: "multiple placeholders", input: "a = ? AND b = ?", expected: "a = $1 AND b = $2", nextIndex: 3},
		{name: "postgres array subscript", dialect: "postgres", input: "ARRAY[?] = ?", expected: "ARRAY[$1] = $2", nextIndex: 3},
		{name: "sqlserver bracket identifier", dialect: "sqlserver", input: "[?] = ?", expected: "[?] = $1", nextIndex: 2},
		{name: "oracle alternative quoted literal", dialect: "oracle", input: "note = q'[it's ?]' AND id = ?", expected: "note = q'[it's ?]' AND id = $1", nextIndex: 2},
		{name: "oracle national alternative quoted literal", dialect: "oracle", input: "note = nq'!it's ?!' AND id = ?", expected: "note = nq'!it's ?!' AND id = $1", nextIndex: 2},
		{name: "oracle multibyte alternative quote delimiter", dialect: "oracle", input: "note = nq'éit's ?é' AND id = ?", expected: "note = nq'éit's ?é' AND id = $1", nextIndex: 2},
		{name: "postgres nested block comment", dialect: "postgres", input: "/* outer /* inner */ don't ? */ id = ?", expected: "/* outer /* inner */ don't ? */ id = $1", nextIndex: 2},
		{name: "sqlserver nested block comment", dialect: "sqlserver", input: "/* outer /* inner */ don't ? */ id = ?", expected: "/* outer /* inner */ don't ? */ id = $1", nextIndex: 2},
		{name: "postgres dollar sign identifier", dialect: "postgres", input: "price$usd$ + ?", expected: "price$usd$ + $1", nextIndex: 2},
		{name: "postgres repeated dollar sign identifier", dialect: "postgres", input: "price$$usd$$ + ?", expected: "price$$usd$$ + $1", nextIndex: 2},
		{name: "postgres json operator in array", dialect: "postgres", input: "ARRAY[data ? 'active'] AS flags, CAST(? AS integer) AS rank", expected: "ARRAY[data ? 'active'] AS flags, CAST($1 AS integer) AS rank", nextIndex: 2},
		{name: "postgres json operator after cast placeholder", dialect: "postgres", input: "?::jsonb ? 'active' AND id = ?", expected: "$1::jsonb ? 'active' AND id = $2", nextIndex: 3},
		{name: "postgres json operator with parenthesized key", dialect: "postgres", input: "data ? (key_column) AND id = ?", expected: "data ? (key_column) AND id = $1", nextIndex: 2},
		{name: "postgres json operator with placeholder key", dialect: "postgres", input: "data ? ? AND id = ?", expected: "data ? $1 AND id = $2", nextIndex: 3},
		{name: "postgres placeholder with bare alias", dialect: "postgres", input: "SELECT ? value FROM data", expected: "SELECT $1 value FROM data", nextIndex: 2},
		{name: "postgres leading concatenation placeholder", dialect: "postgres", input: "?||' suffix' AS label", expected: "$1||' suffix' AS label", nextIndex: 2},
		{name: "postgres bitwise or placeholder", dialect: "postgres", input: "bitmask = ?|1", expected: "bitmask = $1|1", nextIndex: 2},
		{name: "postgres similar to placeholder", dialect: "postgres", input: "name SIMILAR TO ? ESCAPE '#' AS matches", expected: "name SIMILAR TO $1 ESCAPE '#' AS matches", nextIndex: 2},
		{name: "postgres fetch first placeholder", dialect: "postgres", input: "SELECT * FROM data ORDER BY id FETCH FIRST ? ROWS ONLY", expected: "SELECT * FROM data ORDER BY id FETCH FIRST $1 ROWS ONLY", nextIndex: 2},
		{name: "postgres time zone placeholder before bare alias", dialect: "postgres", input: "now() AT TIME ZONE ? tz", expected: "now() AT TIME ZONE $1 tz", nextIndex: 2},
		{name: "postgres json any operator", dialect: "postgres", input: "data ?| ARRAY['active'] AND id = ?", expected: "data ?| ARRAY['active'] AND id = $1", nextIndex: 2},
		{name: "postgres json all operator", dialect: "postgres", input: "data ?& ARRAY['active'] AND id = ?", expected: "data ?& ARRAY['active'] AND id = $1", nextIndex: 2},
		{name: "postgres json any operator with bare array column", dialect: "postgres", input: "data ?| allowed_keys AND id = ?", expected: "data ?| allowed_keys AND id = $1", nextIndex: 2},
		{name: "postgres json all operator with bare array column", dialect: "postgres", input: "data ?& allowed_keys AND id = ?", expected: "data ?& allowed_keys AND id = $1", nextIndex: 2},
		{name: "postgres json operator with comments between tokens", dialect: "postgres", input: "data /* left */ ?| /* right */ allowed_keys AND id = ?", expected: "data /* left */ ?| /* right */ allowed_keys AND id = $1", nextIndex: 2},
		{name: "postgres json operator with key column", dialect: "postgres", input: "data ? key_column AND id = ?", expected: "data ? key_column AND id = $1", nextIndex: 2},
		{name: "postgres json operator with escaped key", dialect: "postgres", input: `data ? E'active' AND id = ?`, expected: `data ? E'active' AND id = $1`, nextIndex: 2},
		{name: "postgres json operator with qualified keyword column", dialect: "postgres", input: "documents.zone ? 'active' AND id = ?", expected: "documents.zone ? 'active' AND id = $1", nextIndex: 2},
		{name: "postgres json operator after unreserved keyword column", dialect: "postgres", input: "CAST(? AS integer), filter ? 'active'", expected: "CAST($1 AS integer), filter ? 'active'", nextIndex: 2},
		{name: "mysql backslash escaped apostrophe", dialect: "mysql", input: `note = 'it\'s ?' AND id = ?`, expected: `note = 'it\'s ?' AND id = $1`, nextIndex: 2},
		{name: "turso bracket identifier", dialect: "turso", input: "[don't ?] = ?", expected: "[don't ?] = $1", nextIndex: 2},
		{name: "array bracket identifier", dialect: "array", input: "[don't ?] = ?", expected: "[don't ?] = $1", nextIndex: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dialect := tt.dialect
			if dialect == "" {
				dialect = "postgres"
			}
			got, nextIndex := replaceQuestionMarkPlaceholders(tt.input, placeholder, 1, dialect, tt.nextIndex-1)
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
			if nextIndex != tt.nextIndex {
				t.Errorf("expected next index %d, got %d", tt.nextIndex, nextIndex)
			}
		})
	}
}

func TestPostgresPlaceholdersSkipQuotedQuestionMarks(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	q.Table("users")
	q.Where("LENGTH('?') = ?", 7)

	sqlText, args := NewBuilder(q).BuildSelect()
	if !strings.Contains(sqlText, "LENGTH('?') = $1") {
		t.Fatalf("expected literal question mark to remain quoted and binding to use $1, got %s", sqlText)
	}
	if len(args) != 1 || args[0] != 7 {
		t.Fatalf("expected one bound argument, got %#v", args)
	}
}

func TestPostgresWherePlaceholdersContinueAfterEarlierBindings(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	q.Select("? AS selected_value", 10)
	q.Table("(SELECT * FROM users WHERE users.score > ?) AS filtered_users", 20)
	q.Join("profiles ON profiles.user_id = users.id AND profiles.region = ?", 30)
	q.Where("age > ?", 40)
	q.Having("COUNT(id) > ?", 50)

	sqlText, args := NewBuilder(q).BuildSelect()
	expected := "SELECT $1 AS selected_value FROM (SELECT * FROM users WHERE users.score > $2) AS filtered_users JOIN profiles ON profiles.user_id = users.id AND profiles.region = $3 WHERE \"age\" > $4 HAVING COUNT(id) > $5"
	if sqlText != expected {
		t.Fatalf("unexpected SQL:\nwant: %s\ngot:  %s", expected, sqlText)
	}
	if len(args) != 5 {
		t.Fatalf("expected five bound arguments, got %#v", args)
	}
	for i, want := range []any{10, 20, 30, 40, 50} {
		if args[i] != want {
			t.Fatalf("argument %d: expected %v, got %#v", i+1, want, args)
		}
	}
}

func TestPostgresNestedSelectSubqueryPlaceholdersAreRenumbered(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	q.Table("users")
	q.Select("? AS selected_value", 10)
	q.Select(func(sub orm.Query) orm.Query {
		return sub.Table("orders").Select("total").Where("total > ?", 20)
	}, "sq")

	sqlText, args := NewBuilder(q).BuildSelect()
	expectedSQL := `SELECT $1 AS selected_value, (SELECT total FROM "orders" WHERE "total" > $2) as "sq" FROM "users"`
	if sqlText != expectedSQL {
		t.Fatalf("unexpected SQL:\nwant: %s\ngot:  %s", expectedSQL, sqlText)
	}
	if len(args) != 2 || args[0] != 10 || args[1] != 20 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestDialectSpecificPlaceholderLexing(t *testing.T) {
	tests := []struct {
		name         string
		driver       dbdriver.Driver
		expression   string
		wantFragment string
	}{
		{
			name:         "postgres array placeholder",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "ARRAY[CAST(? AS integer)] AS ids",
			wantFragment: "ARRAY[CAST($1 AS integer)]",
		},
		{
			name:         "postgres json operator in array",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "ARRAY[data ? 'active'] AS flags, CAST(? AS integer) AS rank",
			wantFragment: "ARRAY[data ? 'active'] AS flags, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json any operator with bare array column",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "data ?| allowed_keys AS any_key, CAST(? AS integer) AS rank",
			wantFragment: "data ?| allowed_keys AS any_key, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json all operator with bare array column",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "data ?& allowed_keys AS all_keys, CAST(? AS integer) AS rank",
			wantFragment: "data ?& allowed_keys AS all_keys, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json operator with comments between tokens",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "data /* left */ ?| /* right */ allowed_keys AS any_key, CAST(? AS integer) AS rank",
			wantFragment: "data /* left */ ?| /* right */ allowed_keys AS any_key, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json operator with key column",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "data ? key_column AS has_key, CAST(? AS integer) AS rank",
			wantFragment: "data ? key_column AS has_key, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json operator with escaped key",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "data ? E'active' AS has_key, CAST(? AS integer) AS rank",
			wantFragment: "data ? E'active' AS has_key, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json operator with qualified keyword column",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "documents.zone ? 'active' AS is_active, CAST(? AS integer) AS rank",
			wantFragment: "documents.zone ? 'active' AS is_active, CAST($1 AS integer) AS rank",
		},
		{
			name:         "postgres json operator after unreserved keyword column",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "CAST(? AS integer) AS rank, filter ? 'active' AS is_active",
			wantFragment: "CAST($1 AS integer) AS rank, filter ? 'active' AS is_active",
		},
		{
			name:         "postgres leading concatenation placeholder",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "?||' suffix' AS label",
			wantFragment: "$1||' suffix' AS label",
		},
		{
			name:         "postgres similar to placeholder",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "name SIMILAR TO ? ESCAPE '#' AS matches",
			wantFragment: "name SIMILAR TO $1 ESCAPE '#' AS matches",
		},
		{
			name:         "oracle alternative quoted string",
			driver:       dbdriver.NewOracle(),
			expression:   "q'[it's ready]' || CAST(? AS VARCHAR2(10)) AS label",
			wantFragment: "q'[it's ready]' || CAST(:1 AS VARCHAR2(10))",
		},
		{
			name:         "postgres nested block comment",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "/* outer /* inner */ don't rewrite */ CAST(? AS integer)",
			wantFragment: "*/ CAST($1 AS integer)",
		},
		{
			name:         "postgres dollar sign identifier",
			driver:       dbdriver.NewPostgreSQL(),
			expression:   "price$usd$ + CAST(? AS integer) AS total",
			wantFragment: "price$usd$ + CAST($1 AS integer)",
		},
		{
			name:         "sqlserver bracket identifier",
			driver:       dbdriver.NewSQLServer(),
			expression:   "[?] + CAST(? AS integer) AS total",
			wantFragment: "[?] + CAST(@p1 AS integer)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQuery(context.Background(), nil, tt.driver, "", nil, nil)
			q.Table("users")
			q.Select(tt.expression, 7)

			sqlText, args := NewBuilder(q).BuildSelect()
			if !strings.Contains(sqlText, tt.wantFragment) {
				t.Fatalf("expected SQL to contain %q, got %s", tt.wantFragment, sqlText)
			}
			if len(args) != 1 || args[0] != 7 {
				t.Fatalf("unexpected args: %#v", args)
			}
		})
	}
}

func TestPostgresJSONOperatorsWithoutBindings(t *testing.T) {
	expressions := []string{
		"data ?| allowed_keys AS any_key",
		"data ?& allowed_keys AS all_keys",
		"data /* left */ ?| /* right */ allowed_keys AS any_key",
		"data ? key_column AS has_key",
		"data ? E'active' AS has_key",
		"documents.zone ? 'active' AS is_active",
	}

	for _, expression := range expressions {
		t.Run(expression, func(t *testing.T) {
			q := NewQuery(context.Background(), nil, dbdriver.NewPostgreSQL(), "", nil, nil)
			q.Table("users")
			q.Select(expression)

			sqlText, args := NewBuilder(q).BuildSelect()
			if !strings.Contains(sqlText, expression) {
				t.Fatalf("expected SQL to preserve %q, got %s", expression, sqlText)
			}
			if len(args) != 0 {
				t.Fatalf("expected no bound arguments, got %#v", args)
			}
		})
	}
}

func TestPostgresExpandedInListDoesNotConsumeJSONOperator(t *testing.T) {
	tests := []struct {
		name     string
		build    func(*Builder) (string, []any)
		wantList string
	}{
		{
			name: "where builder",
			build: func(b *Builder) (string, []any) {
				return b.buildWheres()
			},
			wantList: "IN ($1, $2)",
		},
		{
			name: "indexed where builder",
			build: func(b *Builder) (string, []any) {
				return b.buildWheresWithIndex(4)
			},
			wantList: "IN ($4, $5)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQuery(context.Background(), nil, dbdriver.NewPostgreSQL(), "", nil, nil)
			q.WhereNot("payload ? 'active' AND id IN (?)", []int{10, 20})

			where, args := tt.build(NewBuilder(q))
			if !strings.Contains(where, "payload ? 'active'") {
				t.Fatalf("expected JSON operator to remain unrewritten, got %s", where)
			}
			if !strings.Contains(where, tt.wantList) {
				t.Fatalf("expected WHERE clause to contain %q, got %s", tt.wantList, where)
			}
			if len(args) != 2 || args[0] != 10 || args[1] != 20 {
				t.Fatalf("unexpected args: %#v", args)
			}
		})
	}
}

func TestPostgresTableCallbacksConsumeOriginalTemplateSlots(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	q.Table(
		"(SELECT CAST(? AS integer) AS first_value, CAST(? AS integer) AS second_value) AS derived",
		func(sub orm.Query) orm.Query {
			return sub.Table("x").Select("CAST(? AS integer)", 10)
		},
		func(sub orm.Query) orm.Query {
			return sub.Table("x").Select("20")
		},
	)

	sqlText, args := NewBuilder(q).BuildSelect()
	expectedSQL := `SELECT * FROM (SELECT CAST((SELECT CAST($1 AS integer) FROM "x") AS integer) AS first_value, CAST((SELECT 20 FROM "x") AS integer) AS second_value) AS derived`
	if sqlText != expectedSQL {
		t.Fatalf("unexpected SQL:\nwant: %s\ngot:  %s", expectedSQL, sqlText)
	}
	if len(args) != 1 || args[0] != 10 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestPostgresHavingCallbackConsumesItsOwnTemplateSlot(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	q.Table("users")
	q.Having("COUNT(id) > ? AND total IN ?", 10, func(sub orm.Query) orm.Query {
		return sub.Table("orders").Where("total > ?", 20)
	})

	sqlText, args := NewBuilder(q).BuildSelect()
	expectedFragment := "HAVING COUNT(id) > $1 AND total IN (SELECT * FROM \"orders\" WHERE \"total\" > $2)"
	if !strings.Contains(sqlText, expectedFragment) {
		t.Fatalf("expected SQL to contain %q, got %s", expectedFragment, sqlText)
	}
	if len(args) != 2 || args[0] != 10 || args[1] != 20 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestPostgresTableCallbacksAndScalarsRemainInTemplateOrder(t *testing.T) {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "postgres"}, "", nil, nil)
	boundCallback := func(value int) func(orm.Query) orm.Query {
		return func(sub orm.Query) orm.Query {
			return sub.Table("x").Select("CAST(? AS integer)", value)
		}
	}
	q.Table(
		"(SELECT CAST(? AS integer) AS first_value, CAST(? AS integer) AS scalar_value, CAST(? AS integer) AS final_value) AS derived",
		boundCallback(10),
		15,
		boundCallback(20),
	)

	sqlText, args := NewBuilder(q).BuildSelect()
	expectedSQL := `SELECT * FROM (SELECT CAST((SELECT CAST($1 AS integer) FROM "x") AS integer) AS first_value, CAST($2 AS integer) AS scalar_value, CAST((SELECT CAST($3 AS integer) FROM "x") AS integer) AS final_value) AS derived`
	if sqlText != expectedSQL {
		t.Fatalf("unexpected SQL:\nwant: %s\ngot:  %s", expectedSQL, sqlText)
	}
	if len(args) != 3 || args[0] != 10 || args[1] != 15 || args[2] != 20 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestMySQLTableCallbackAfterBackslashEscapedApostrophe(t *testing.T) {
	q := NewQuery(context.Background(), nil, dbdriver.NewMySQL(), "", nil, nil)
	q.Table(`(SELECT 'it\'s ready' AS label, ? AS val) AS derived`, func(sub orm.Query) orm.Query {
		return sub.Table("users").Select("MAX(id)")
	})

	sqlText, args := NewBuilder(q).BuildSelect()
	if !strings.Contains(sqlText, "(SELECT MAX(id) FROM") || strings.Contains(sqlText, "? AS val") {
		t.Fatalf("expected callback to replace its template slot, got %s", sqlText)
	}
	if len(args) != 0 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestMySQLHavingCallbackAfterBackslashEscapedApostrophe(t *testing.T) {
	q := NewQuery(context.Background(), nil, dbdriver.NewMySQL(), "", nil, nil)
	q.Table("users")
	q.Having(`'it\'s ready' != '' AND COUNT(id) IN ?`, func(sub orm.Query) orm.Query {
		return sub.Table("users").Select("MAX(id)")
	})

	sqlText, args := NewBuilder(q).BuildSelect()
	if !strings.Contains(sqlText, "COUNT(id) IN (SELECT MAX(id) FROM") {
		t.Fatalf("expected HAVING callback to replace its template slot, got %s", sqlText)
	}
	if len(args) != 0 {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestSQLiteStyleTableCallbackAfterBracketIdentifierApostrophe(t *testing.T) {
	tests := []struct {
		name   string
		driver dbdriver.Driver
	}{
		{name: "turso", driver: dbdriver.NewTurso()},
		{name: "array", driver: dbdriver.NewArray()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := NewQuery(context.Background(), nil, tt.driver, "", nil, nil)
			q.Table(`(SELECT [Customer's Name], ? AS val FROM users) AS derived`, func(sub orm.Query) orm.Query {
				return sub.Table("users").Select("MAX(id)")
			})

			sqlText, args := NewBuilder(q).BuildSelect()
			if !strings.Contains(sqlText, "(SELECT MAX(id) FROM") || strings.Contains(sqlText, "? AS val") {
				t.Fatalf("expected callback to replace its template slot, got %s", sqlText)
			}
			if len(args) != 0 {
				t.Fatalf("unexpected args: %#v", args)
			}
		})
	}
}
