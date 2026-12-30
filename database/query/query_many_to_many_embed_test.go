package query_test

import (
	"context"
	"database/sql"
	"testing"

	dbdriver "github.com/dracory/neat/database/driver"
	neatorm "github.com/dracory/neat/database/orm"
	"github.com/dracory/neat/database/query"
	_ "modernc.org/sqlite"
)

func TestManyToManyEmbeddedStringIDKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id, name) VALUES ('u1', 'Embedded')",
		"INSERT INTO roles (id) VALUES ('r1')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		ID string `db:"id"`
	}
	type User struct {
		neatorm.StringID
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{Name: "Embedded"}
	user.ID = "u1"
	q := query.NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Model(&user).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach with embedded StringID failed: %v", err)
	}

	var users []User
	if err := q.Model(&User{}).With("Roles").Find(&users); err != nil {
		t.Fatalf("eager Find with embedded StringID failed: %v", err)
	}
	if len(users) != 1 || users[0].ID != "u1" || len(users[0].Roles) != 1 || users[0].Roles[0].ID != "r1" {
		t.Fatalf("embedded StringID did not round trip through eager loading: %#v", users)
	}
}

func TestManyToManyPointerEmbeddedStringIDKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id, name) VALUES ('u1', 'Pointer')",
		"INSERT INTO roles (id) VALUES ('r1')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		ID string `db:"id"`
	}
	type User struct {
		*neatorm.StringID
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	q := query.NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	user := User{StringID: &neatorm.StringID{ID: "u1"}, Name: "Pointer"}
	if err := q.Model(&user).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach with initialized pointer StringID failed: %v", err)
	}
	var parentID string
	if err := db.QueryRow("SELECT user_id FROM user_roles WHERE role_id = 'r1'").Scan(&parentID); err != nil {
		t.Fatalf("Failed to read pivot row: %v", err)
	}
	if parentID != "u1" {
		t.Fatalf("pointer StringID wrote wrong parent key %q", parentID)
	}

	nilUser := User{Name: "Missing"}
	if err := q.Model(&nilUser).Association("Roles").Attach("r1"); err == nil {
		t.Fatal("Expected nil pointer StringID key to return an error, not panic or attach")
	}
}
