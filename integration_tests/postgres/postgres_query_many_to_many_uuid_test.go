//go:build integration

package postgres_test

import (
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
)

type postgresUUIDTextRole struct {
	ID   string
	Name string
}

func (postgresUUIDTextRole) TableName() string { return "uuid_text_roles" }

type postgresUUIDTextUser struct {
	ID    string
	Roles []postgresUUIDTextRole `neat:"many_to_many:uuid_text_user_roles;foreignPivotKey:user_id;relatedPivotKey:role_id"`
}

func (postgresUUIDTextUser) TableName() string { return "uuid_text_users" }

func TestPostgreSQLIntegrationManyToManyOrderedTextUUIDPivot(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	db := SetupPostgresConnection(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("Failed to get SQL database: %v", err)
	}

	statements := []string{
		`DROP TABLE IF EXISTS uuid_text_user_roles`,
		`DROP TABLE IF EXISTS uuid_text_roles`,
		`DROP TABLE IF EXISTS uuid_text_users`,
		`CREATE TABLE uuid_text_users (id TEXT PRIMARY KEY)`,
		`CREATE TABLE uuid_text_roles (id UUID PRIMARY KEY, name TEXT)`,
		`CREATE TABLE uuid_text_user_roles (user_id TEXT, role_id TEXT)`,
		`INSERT INTO uuid_text_users (id) VALUES ('user-1')`,
		`INSERT INTO uuid_text_roles (id, name) VALUES ('11111111-1111-1111-1111-111111111111', 'first'), ('22222222-2222-2222-2222-222222222222', 'second')`,
		`INSERT INTO uuid_text_user_roles (user_id, role_id) VALUES ('user-1', '11111111-1111-1111-1111-111111111111'), ('user-1', '22222222-2222-2222-2222-222222222222')`,
	}
	for _, statement := range statements {
		if _, err := sqlDB.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = sqlDB.Exec(`DROP TABLE IF EXISTS uuid_text_user_roles`)
		_, _ = sqlDB.Exec(`DROP TABLE IF EXISTS uuid_text_roles`)
		_, _ = sqlDB.Exec(`DROP TABLE IF EXISTS uuid_text_users`)
	})

	var users []postgresUUIDTextUser
	err = db.Query().Model(&postgresUUIDTextUser{}).With("Roles", func(q orm.Query) orm.Query {
		return q.Order("name DESC").Limit(1)
	}).Find(&users)
	if err != nil {
		t.Fatalf("ordered many-to-many loading with text-backed UUID pivot failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Roles) != 1 || users[0].Roles[0].Name != "second" {
		t.Fatalf("ordered text-backed UUID roles were not loaded correctly: %+v", users)
	}
}
