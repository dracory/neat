package assert

import (
	"os"
	"strings"
	"testing"

	"github.com/dracory/neat"
	contractsdatabase "github.com/dracory/neat/contracts/database"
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

type createPrefixedSnapshotTablesMigration struct {
	migrator.BaseMigration
}

func (m *createPrefixedSnapshotTablesMigration) Signature() string {
	return "2026_06_01_000001_create_prefixed_snapshot_tables"
}

func (m *createPrefixedSnapshotTablesMigration) Description() string {
	return "Creates prefixed snapshot tables"
}

func (m *createPrefixedSnapshotTablesMigration) Up() error {
	if !m.GetSchema().HasTable("snapshot_users") {
		if err := m.GetSchema().Create("snapshot_users", func(blueprint contractsschema.Blueprint) {
			blueprint.ID()
			blueprint.String("name")
			blueprint.Unique("name")
		}); err != nil {
			return err
		}
	}
	if m.GetSchema().HasTable("snapshot_posts") {
		return nil
	}
	return m.GetSchema().Sql(`CREATE TABLE pre_snapshot_posts (
		id INTEGER PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES pre_snapshot_users(id),
		title TEXT NOT NULL
	)`)
}

func (m *createPrefixedSnapshotTablesMigration) Down() error {
	if err := m.GetSchema().Sql("DROP TABLE IF EXISTS pre_snapshot_posts"); err != nil {
		return err
	}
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

	path := snapshotPathForNames("TestSchemaSnapshot", "migration", directory)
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

func TestCaptureSchemaUsesPhysicalNamesWithPrefix(t *testing.T) {
	config := neat.DBConfig{
		Default: "sqlite",
		Connections: map[string]neat.ConnectionConfig{
			"sqlite": {
				Driver:   contractsdatabase.DriverSqlite,
				Database: ":memory:",
				Prefix:   "pre_",
			},
		},
	}
	db, err := neat.New(config)
	if err != nil {
		t.Fatalf("failed to open prefixed database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	migration := &createPrefixedSnapshotTablesMigration{}
	migration.SetSchema(db.Schema())
	if err := migration.Up(); err != nil {
		t.Fatalf("failed to run prefixed migration: %v", err)
	}

	payload, err := captureSchema(db.Schema(), migration.Signature(), migration.Description())
	if err != nil {
		t.Fatalf("prefixed schema capture failed: %v", err)
	}

	tables := make(map[string]schemaTableSnapshot, len(payload.Tables))
	for _, table := range payload.Tables {
		tables[table.Name] = table
	}
	users, ok := tables["pre_snapshot_users"]
	if !ok {
		t.Fatalf("expected pre_snapshot_users in capture: %#v", payload.Tables)
	}
	if len(users.Columns) != 2 || len(users.Indexes) == 0 {
		t.Fatalf("expected prefixed user columns and indexes, got columns=%#v indexes=%#v", users.Columns, users.Indexes)
	}

	posts, ok := tables["pre_snapshot_posts"]
	if !ok {
		t.Fatalf("expected pre_snapshot_posts in capture: %#v", payload.Tables)
	}
	if len(posts.Columns) != 3 {
		t.Fatalf("expected prefixed post columns, got %#v", posts.Columns)
	}
	if len(posts.ForeignKeys) != 1 || posts.ForeignKeys[0].ForeignTable != "pre_snapshot_users" {
		t.Fatalf("expected prefixed post foreign key, got %#v", posts.ForeignKeys)
	}
}

type schemaQualifiedCaptureSchema struct {
	contractsschema.Schema
	columnSchemas     []string
	indexSchemas      []string
	foreignKeySchemas []string
}

func (s *schemaQualifiedCaptureSchema) GetTables() ([]contractsschema.Table, error) {
	return []contractsschema.Table{{Name: "events", Schema: "audit"}}, nil
}

func (s *schemaQualifiedCaptureSchema) GetViews() ([]contractsschema.View, error) {
	return []contractsschema.View{}, nil
}

func (s *schemaQualifiedCaptureSchema) GetColumnsPhysical(schemaName, _ string) ([]contractsschema.Column, error) {
	s.columnSchemas = append(s.columnSchemas, schemaName)
	return []contractsschema.Column{}, nil
}

func (s *schemaQualifiedCaptureSchema) GetIndexesPhysical(schemaName, _ string) ([]contractsschema.Index, error) {
	s.indexSchemas = append(s.indexSchemas, schemaName)
	return []contractsschema.Index{}, nil
}

func (s *schemaQualifiedCaptureSchema) GetForeignKeysPhysical(schemaName, _ string) ([]contractsschema.ForeignKey, error) {
	s.foreignKeySchemas = append(s.foreignKeySchemas, schemaName)
	return []contractsschema.ForeignKey{}, nil
}

func TestCaptureSchemaPassesOwningSchemaToPhysicalLookups(t *testing.T) {
	schema := &schemaQualifiedCaptureSchema{}
	if _, err := captureSchema(schema, "signature", "description"); err != nil {
		t.Fatalf("schema-qualified capture failed: %v", err)
	}

	for name, schemas := range map[string][]string{
		"columns":     schema.columnSchemas,
		"indexes":     schema.indexSchemas,
		"foreignKeys": schema.foreignKeySchemas,
	} {
		if len(schemas) != 1 || schemas[0] != "audit" {
			t.Errorf("expected %s lookup in audit schema, got %#v", name, schemas)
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
