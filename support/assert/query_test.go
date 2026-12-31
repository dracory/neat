package assert

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dracory/neat"
	"github.com/dracory/neat/contracts/database/orm"
	_ "modernc.org/sqlite"
)

type snapshotUser struct {
	ID   uint
	Name string
}

func (snapshotUser) TableName() string {
	return "users"
}

func TestQuerySnapshot(t *testing.T) {
	db := newSnapshotTestDatabase(t)
	seedSnapshotUsers(t, db)
	directory := t.TempDir()

	t.Setenv(UpdateSnapshotsEnv, "true")
	QuerySnapshot(t, snapshotUserQuery(db), WithSnapshotDirectory(directory), WithSnapshotName("users"))

	t.Setenv(UpdateSnapshotsEnv, "false")
	QuerySnapshot(t, snapshotUserQuery(db), WithSnapshotDirectory(directory), WithSnapshotName("users"))

	path := snapshotPathForNames("TestQuerySnapshot", "users", directory)
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read query snapshot: %v", err)
	}

	var payload struct {
		Version int      `json:"version"`
		Kind    string   `json:"kind"`
		SQL     string   `json:"sql"`
		Columns []string `json:"columns"`
		Rows    [][]any  `json:"rows"`
	}
	if err := json.Unmarshal(contents, &payload); err != nil {
		t.Fatalf("failed to decode query snapshot: %v", err)
	}
	if payload.Version != 1 || payload.Kind != "query" {
		t.Fatalf("unexpected snapshot metadata: version=%d kind=%q", payload.Version, payload.Kind)
	}
	if !strings.Contains(payload.SQL, "SELECT") || !strings.Contains(payload.SQL, "users") {
		t.Fatalf("snapshot SQL does not describe the users query: %q", payload.SQL)
	}
	nameIndex := -1
	for i, column := range payload.Columns {
		if column == "name" {
			nameIndex = i
			break
		}
	}
	if len(payload.Rows) != 1 || nameIndex == -1 || payload.Rows[0][nameIndex] != "Ada" {
		t.Fatalf("unexpected snapshot rows: columns=%#v rows=%#v", payload.Columns, payload.Rows)
	}
}

func TestQuerySnapshotPreservesDuplicateColumnLabels(t *testing.T) {
	db := newSnapshotTestDatabase(t)
	seedSnapshotUsers(t, db)
	if _, err := db.Query().Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, title TEXT NOT NULL)"); err != nil {
		t.Fatalf("failed to create posts table: %v", err)
	}
	if _, err := db.Query().Exec("INSERT INTO posts (id, user_id, title) VALUES (10, 1, 'First post')"); err != nil {
		t.Fatalf("failed to seed posts: %v", err)
	}
	directory := t.TempDir()
	t.Setenv(UpdateSnapshotsEnv, "true")

	query := db.Query().Table("users").Join("posts ON users.id = posts.user_id").OrderBy("users.id", "asc")
	QuerySnapshot(t, query, WithSnapshotDirectory(directory), WithSnapshotName("join"))

	path := snapshotPathForNames("TestQuerySnapshotPreservesDuplicateColumnLabels", "join", directory)
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read join snapshot: %v", err)
	}
	var payload struct {
		Columns []string `json:"columns"`
		Rows    [][]any  `json:"rows"`
	}
	if err := json.Unmarshal(contents, &payload); err != nil {
		t.Fatalf("failed to decode join snapshot: %v", err)
	}
	if len(payload.Columns) < 3 || payload.Columns[0] != "id" || payload.Columns[2] != "id" {
		t.Fatalf("expected duplicate id columns, got %#v", payload.Columns)
	}
	if len(payload.Rows) != 1 || len(payload.Rows[0]) < 3 || payload.Rows[0][0] != float64(1) || payload.Rows[0][2] != float64(10) {
		t.Fatalf("expected positional duplicate column values, got %#v", payload.Rows)
	}
}

func newSnapshotTestDatabase(t *testing.T) *neat.Database {
	t.Helper()
	db, err := neat.NewFromDSN("sqlite://:memory:")
	if err != nil {
		t.Fatalf("failed to open test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedSnapshotUsers(t *testing.T, db *neat.Database) {
	t.Helper()
	if _, err := db.Query().Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL)"); err != nil {
		t.Fatalf("failed to create users table: %v", err)
	}
	if _, err := db.Query().Exec("INSERT INTO users (id, name) VALUES (1, 'Ada'), (2, 'Grace')"); err != nil {
		t.Fatalf("failed to seed users: %v", err)
	}
}

func snapshotUserQuery(db *neat.Database) orm.Query {
	return db.Query().Model(&snapshotUser{}).Where("id = ?", 1)
}
