package assert

import (
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
)

type querySnapshot struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	SQL     string `json:"sql"`
	Rows    []any  `json:"rows"`
}

// QuerySnapshot executes q and compares its SQL and rows with a stored snapshot.
// Use deterministic test data and an explicit ORDER BY when row order matters.
func QuerySnapshot(tb testing.TB, q orm.Query, options ...SnapshotOption) {
	tb.Helper()
	if q == nil {
		tb.Fatal("query snapshot requires a non-nil query")
	}

	sql := q.ToSql().Get(nil)
	rows, err := q.GetAsVar()
	if err != nil {
		tb.Fatalf("query snapshot failed: %v", err)
	}
	if rows == nil {
		rows = []any{}
	}

	assertSnapshot(tb, querySnapshot{
		Version: 1,
		Kind:    "query",
		SQL:     sql,
		Rows:    rows,
	}, options)
}
