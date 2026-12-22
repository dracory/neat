package query

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
)

func countQuestionMarkPlaceholders(sqlText string) int {
	_, nextIndex := replaceQuestionMarkPlaceholders(sqlText, func(int) string { return "?" }, 1)
	return nextIndex - 1
}

func TestReplaceQuestionMarkPlaceholders(t *testing.T) {
	placeholder := func(n int) string { return "$" + strconv.Itoa(n) }
	tests := []struct {
		name      string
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, nextIndex := replaceQuestionMarkPlaceholders(tt.input, placeholder, 1)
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
