package assert

import (
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
)

// querySnapshot is the versioned JSON payload stored for query output.
type querySnapshot struct {
	Version int      `json:"version"`
	Kind    string   `json:"kind"`
	SQL     string   `json:"sql"`
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

// positionalRowsQuery exposes row values without collapsing duplicate column labels.
type positionalRowsQuery interface {
	GetPositionalRows() ([]string, [][]any, error)
}

// QuerySnapshot executes q and compares its SQL and rows with a stored snapshot.
// Use deterministic test data and an explicit ORDER BY when row order matters.
func QuerySnapshot(tb testing.TB, q orm.Query, options ...SnapshotOption) {
	tb.Helper()
	if q == nil {
		tb.Fatal("query snapshot requires a non-nil query")
	}

	positionalQuery, ok := q.(positionalRowsQuery)
	if !ok {
		tb.Fatal("query snapshot requires a query supporting positional rows")
	}

	sql := q.ToSql().Get(nil)
	columns, rows, err := positionalQuery.GetPositionalRows()
	if err != nil {
		tb.Fatalf("query snapshot failed: %v", err)
	}
	if columns == nil {
		columns = []string{}
	}
	if rows == nil {
		rows = [][]any{}
	}

	assertSnapshot(tb, querySnapshot{
		Version: 1,
		Kind:    "query",
		SQL:     sql,
		Columns: columns,
		Rows:    rows,
	}, options)
}
