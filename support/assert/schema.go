package assert

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	contractsschema "github.com/dracory/neat/contracts/database/schema"
	"github.com/dracory/neat/database/migrator"
)

// schemaSnapshot is the versioned JSON payload stored for a migration schema.
type schemaSnapshot struct {
	Version     int                   `json:"version"`
	Kind        string                `json:"kind"`
	Signature   string                `json:"signature"`
	Description string                `json:"description"`
	Tables      []schemaTableSnapshot `json:"tables"`
	Views       []schemaViewSnapshot  `json:"views"`
}

// schemaTableSnapshot contains stable table metadata independent of database-specific ordering.
type schemaTableSnapshot struct {
	Collation   string                     `json:"collation"`
	Comment     *string                    `json:"comment"`
	Engine      string                     `json:"engine"`
	Name        string                     `json:"name"`
	Schema      string                     `json:"schema"`
	Columns     []schemaColumnSnapshot     `json:"columns"`
	Indexes     []schemaIndexSnapshot      `json:"indexes"`
	ForeignKeys []schemaForeignKeySnapshot `json:"foreignKeys"`
}

// schemaColumnSnapshot contains the column attributes captured in a schema snapshot.
type schemaColumnSnapshot struct {
	Autoincrement bool   `json:"autoincrement"`
	Collation     string `json:"collation"`
	Comment       string `json:"comment"`
	Default       string `json:"default"`
	Name          string `json:"name"`
	Nullable      bool   `json:"nullable"`
	Type          string `json:"type"`
	TypeName      string `json:"typeName"`
}

// schemaIndexSnapshot contains the index attributes captured in a schema snapshot.
type schemaIndexSnapshot struct {
	Columns []string `json:"columns"`
	Name    string   `json:"name"`
	Primary bool     `json:"primary"`
	Type    string   `json:"type"`
	Unique  bool     `json:"unique"`
}

// schemaForeignKeySnapshot contains the foreign-key attributes captured in a schema snapshot.
type schemaForeignKeySnapshot struct {
	Name           string   `json:"name"`
	Columns        []string `json:"columns"`
	ForeignSchema  string   `json:"foreignSchema"`
	ForeignTable   string   `json:"foreignTable"`
	ForeignColumns []string `json:"foreignColumns"`
	OnUpdate       string   `json:"onUpdate"`
	OnDelete       string   `json:"onDelete"`
}

// schemaViewSnapshot contains the view attributes captured in a schema snapshot.
type schemaViewSnapshot struct {
	Name       string `json:"name"`
	Schema     string `json:"schema"`
	Definition string `json:"definition"`
}

// physicalSchemaInspector exposes metadata lookups for physical table identities.
type physicalSchemaInspector interface {
	GetColumnsPhysical(schemaName, table string) ([]contractsschema.Column, error)
	GetIndexesPhysical(schemaName, table string) ([]contractsschema.Index, error)
	GetForeignKeysPhysical(schemaName, table string) ([]contractsschema.ForeignKey, error)
}

// SchemaSnapshot runs migration.Up and compares the resulting database schema
// with a stored snapshot. Use it with an isolated test database; the migration
// must already have its schema injected with SetSchema.
func SchemaSnapshot(tb testing.TB, migration migrator.MigrationInterface, options ...SnapshotOption) {
	tb.Helper()
	if migration == nil {
		tb.Fatal("schema snapshot requires a non-nil migration")
	}

	schema := migration.GetSchema()
	if schema == nil {
		tb.Fatalf("schema snapshot migration %q has no schema", migration.Signature())
	}
	if err := migration.Up(); err != nil {
		tb.Fatalf("schema snapshot migration %q failed: %v", migration.Signature(), err)
	}

	payload, err := captureSchema(schema, migration.Signature(), migration.Description())
	if err != nil {
		tb.Fatalf("schema snapshot migration %q could not inspect schema: %v", migration.Signature(), err)
	}
	assertSnapshot(tb, payload, options)
}

// captureSchema collects deterministic table and view metadata for a migrated schema.
func captureSchema(schema contractsschema.Schema, signature, description string) (schemaSnapshot, error) {
	inspector, ok := schema.(physicalSchemaInspector)
	if !ok {
		return schemaSnapshot{}, fmt.Errorf("schema does not support physical table metadata inspection")
	}

	tables, err := schema.GetTables()
	if err != nil {
		return schemaSnapshot{}, fmt.Errorf("get tables: %w", err)
	}
	views, err := schema.GetViews()
	if err != nil {
		return schemaSnapshot{}, fmt.Errorf("get views: %w", err)
	}

	result := schemaSnapshot{
		Version:     1,
		Kind:        "schema",
		Signature:   signature,
		Description: description,
		Tables:      make([]schemaTableSnapshot, 0, len(tables)),
		Views:       make([]schemaViewSnapshot, 0, len(views)),
	}

	sort.SliceStable(tables, func(i, j int) bool {
		if tables[i].Schema != tables[j].Schema {
			return tables[i].Schema < tables[j].Schema
		}
		return tables[i].Name < tables[j].Name
	})

	for _, table := range tables {
		columns, err := inspector.GetColumnsPhysical(table.Schema, table.Name)
		if err != nil {
			return schemaSnapshot{}, fmt.Errorf("get columns for %s: %w", table.Name, err)
		}
		indexes, err := inspector.GetIndexesPhysical(table.Schema, table.Name)
		if err != nil {
			return schemaSnapshot{}, fmt.Errorf("get indexes for %s: %w", table.Name, err)
		}
		foreignKeys, err := inspector.GetForeignKeysPhysical(table.Schema, table.Name)
		if err != nil {
			return schemaSnapshot{}, fmt.Errorf("get foreign keys for %s: %w", table.Name, err)
		}

		sort.SliceStable(indexes, func(i, j int) bool {
			if indexes[i].Name != indexes[j].Name {
				return indexes[i].Name < indexes[j].Name
			}
			return strings.Join(indexes[i].Columns, "\x00") < strings.Join(indexes[j].Columns, "\x00")
		})
		sort.SliceStable(foreignKeys, func(i, j int) bool {
			if foreignKeys[i].Name != foreignKeys[j].Name {
				return foreignKeys[i].Name < foreignKeys[j].Name
			}
			return strings.Join(foreignKeys[i].Columns, "\x00") < strings.Join(foreignKeys[j].Columns, "\x00")
		})

		result.Tables = append(result.Tables, schemaTableSnapshot{
			Collation:   table.Collation,
			Comment:     table.Comment,
			Engine:      table.Engine,
			Name:        table.Name,
			Schema:      table.Schema,
			Columns:     snapshotColumns(columns),
			Indexes:     snapshotIndexes(indexes),
			ForeignKeys: snapshotForeignKeys(foreignKeys),
		})
	}

	sort.SliceStable(views, func(i, j int) bool {
		if views[i].Schema != views[j].Schema {
			return views[i].Schema < views[j].Schema
		}
		return views[i].Name < views[j].Name
	})
	for _, view := range views {
		result.Views = append(result.Views, schemaViewSnapshot{
			Name:       view.Name,
			Schema:     view.Schema,
			Definition: view.Definition,
		})
	}

	return result, nil
}

// snapshotColumns converts schema columns into their stable JSON representation.
func snapshotColumns(columns []contractsschema.Column) []schemaColumnSnapshot {
	result := make([]schemaColumnSnapshot, 0, len(columns))
	for _, column := range columns {
		result = append(result, schemaColumnSnapshot{
			Autoincrement: column.Autoincrement,
			Collation:     column.Collation,
			Comment:       column.Comment,
			Default:       column.Default,
			Name:          column.Name,
			Nullable:      column.Nullable,
			Type:          column.Type,
			TypeName:      column.TypeName,
		})
	}
	return result
}

// snapshotIndexes converts schema indexes into their stable JSON representation.
func snapshotIndexes(indexes []contractsschema.Index) []schemaIndexSnapshot {
	result := make([]schemaIndexSnapshot, 0, len(indexes))
	for _, index := range indexes {
		columns := append([]string{}, index.Columns...)
		result = append(result, schemaIndexSnapshot{
			Columns: columns,
			Name:    index.Name,
			Primary: index.Primary,
			Type:    index.Type,
			Unique:  index.Unique,
		})
	}
	return result
}

// snapshotForeignKeys converts schema foreign keys into their stable JSON representation.
func snapshotForeignKeys(foreignKeys []contractsschema.ForeignKey) []schemaForeignKeySnapshot {
	result := make([]schemaForeignKeySnapshot, 0, len(foreignKeys))
	for _, foreignKey := range foreignKeys {
		result = append(result, schemaForeignKeySnapshot{
			Name:           foreignKey.Name,
			Columns:        append([]string{}, foreignKey.Columns...),
			ForeignSchema:  foreignKey.ForeignSchema,
			ForeignTable:   foreignKey.ForeignTable,
			ForeignColumns: append([]string{}, foreignKey.ForeignColumns...),
			OnUpdate:       foreignKey.OnUpdate,
			OnDelete:       foreignKey.OnDelete,
		})
	}
	return result
}
