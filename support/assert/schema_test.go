package assert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	contractsschema "github.com/dracory/neat/contracts/database/schema"
	"github.com/dracory/neat/database/migrator"
)

type createSnapshotUsersMigration struct {
	migrator.BaseMigration
}

func (m *createSnapshotUsersMigration) Signature() string {
	return "2026_06_01_000000_create_snapshot_users_table"
}

func (m *createSnapshotUsersMigration) Description() string {
	return "Creates the snapshot users table"
}

func (m *createSnapshotUsersMigration) Up() error {
	if m.GetSchema().HasTable("snapshot_users") {
		return nil
	}
	return m.GetSchema().Create("snapshot_users", func(blueprint contractsschema.Blueprint) {
		blueprint.ID()
		blueprint.String("name")
		blueprint.Unique("name")
	})
}

func (m *createSnapshotUsersMigration) Down() error {
	return m.GetSchema().DropIfExists("snapshot_users")
}

func TestSchemaSnapshot(t *testing.T) {
	db := newSnapshotTestDatabase(t)
	directory := t.TempDir()
	migration := &createSnapshotUsersMigration{}
	migration.SetSchema(db.Schema())

	t.Setenv(UpdateSnapshotsEnv, "true")
	SchemaSnapshot(t, migration, WithSnapshotDirectory(directory), WithSnapshotName("migration"))

	t.Setenv(UpdateSnapshotsEnv, "false")
	SchemaSnapshot(t, migration, WithSnapshotDirectory(directory), WithSnapshotName("migration"))

	path := filepath.Join(directory, "TestSchemaSnapshot_migration.snap.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read schema snapshot: %v", err)
	}
	text := string(contents)
	for _, expected := range []string{
		`"kind": "schema"`,
		`"signature": "2026_06_01_000000_create_snapshot_users_table"`,
		`"name": "snapshot_users"`,
		`"name": "name"`,
	} {
		if !strings.Contains(text, expected) {
			t.Errorf("expected schema snapshot to contain %s", expected)
		}
	}
}

func TestCaptureSchemaProducesDeterministicMetadata(t *testing.T) {
	db := newSnapshotTestDatabase(t)
	migration := &createSnapshotUsersMigration{}
	migration.SetSchema(db.Schema())
	if err := migration.Up(); err != nil {
		t.Fatalf("failed to run migration: %v", err)
	}

	first, err := captureSchema(db.Schema(), migration.Signature(), migration.Description())
	if err != nil {
		t.Fatalf("first schema capture failed: %v", err)
	}
	second, err := captureSchema(db.Schema(), migration.Signature(), migration.Description())
	if err != nil {
		t.Fatalf("second schema capture failed: %v", err)
	}

	if len(first.Tables) != 1 || first.Tables[0].Name != "snapshot_users" {
		t.Fatalf("unexpected tables in schema capture: %#v", first.Tables)
	}
	if len(first.Tables[0].Columns) != 2 {
		t.Fatalf("expected two columns, got %#v", first.Tables[0].Columns)
	}
	if first.Tables[0].Columns[0].Name != "id" || first.Tables[0].Columns[1].Name != "name" {
		t.Fatalf("unexpected column order: %#v", first.Tables[0].Columns)
	}
	if len(first.Tables[0].Indexes) == 0 {
		t.Fatal("expected the unique name index in schema capture")
	}
	if len(first.Views) != 0 {
		t.Fatalf("expected no views, got %#v", first.Views)
	}
	if len(second.Tables) != len(first.Tables) || second.Tables[0].Name != first.Tables[0].Name {
		t.Fatalf("schema captures are not deterministic: %#v vs %#v", first, second)
	}
}
