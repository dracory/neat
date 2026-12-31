package assert

import (
	"encoding/json"
	"os"
	"path/filepath"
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

	path := filepath.Join(directory, "TestQuerySnapshot_users.snap.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read query snapshot: %v", err)
	}

	var payload struct {
		Version int              `json:"version"`
		Kind    string           `json:"kind"`
		SQL     string           `json:"sql"`
		Rows    []map[string]any `json:"rows"`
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
	if len(payload.Rows) != 1 || payload.Rows[0]["name"] != "Ada" {
		t.Fatalf("unexpected snapshot rows: %#v", payload.Rows)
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
