package query

import (
	"context"
	"database/sql"
	"sort"
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/association"
	dbdriver "github.com/dracory/neat/database/driver"
	_ "modernc.org/sqlite"
)

func setupManyToManyTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT)",
		`CREATE TABLE user_roles (
			user_id INTEGER NOT NULL,
			role_id INTEGER NOT NULL,
			assigned_by TEXT,
			PRIMARY KEY (user_id, role_id)
		)`,
		"INSERT INTO users (id, name) VALUES (1, 'John'), (2, 'Jane')",
		"INSERT INTO roles (id, name) VALUES (1, 'admin'), (2, 'editor'), (3, 'viewer')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup %q: %v", statement, err)
		}
	}
	return db
}

func TestManyToManyAssociationOperations(t *testing.T) {
	db := setupManyToManyTestDB(t)

	type Role struct {
		ID   uint   `db:"id"`
		Name string `db:"name"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{ID: 1, Name: "John"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	assoc := q.Model(&user).Association("Roles")

	if err := assoc.Attach(&Role{ID: 1}, Role{ID: 2}); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if err := assoc.Attach(2); err != nil {
		t.Fatalf("duplicate Attach failed: %v", err)
	}
	if count := assoc.Count(); count != 2 {
		t.Fatalf("Expected count 2 after attach, got %d", count)
	}

	var roles []Role
	if err := assoc.Find(&roles); err != nil {
		t.Fatalf("Find failed: %v", err)
	}
	if len(roles) != 2 {
		t.Fatalf("Expected 2 roles, got %d", len(roles))
	}
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	sort.Strings(names)
	if names[0] != "admin" || names[1] != "editor" {
		t.Fatalf("Unexpected roles: %v", names)
	}

	if err := assoc.AttachWithPivot(3, map[string]any{"assigned_by": "seed"}); err != nil {
		t.Fatalf("AttachWithPivot failed: %v", err)
	}
	var assignedBy string
	if err := db.QueryRow("SELECT assigned_by FROM user_roles WHERE user_id = 1 AND role_id = 3").Scan(&assignedBy); err != nil {
		t.Fatalf("Failed to read pivot data: %v", err)
	}
	if assignedBy != "seed" {
		t.Fatalf("Expected pivot data 'seed', got %q", assignedBy)
	}
	manyToMany := assoc.(*association.ManyToMany)
	pivotRows, err := manyToMany.PivotRows()
	if err != nil {
		t.Fatalf("PivotRows failed: %v", err)
	}
	if len(pivotRows) != 3 {
		t.Fatalf("Expected 3 pivot rows, got %d", len(pivotRows))
	}

	if err := assoc.Sync([]uint{2, 3}); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	rows, err := db.Query("SELECT role_id FROM user_roles WHERE user_id = 1 ORDER BY role_id")
	if err != nil {
		t.Fatalf("Failed to query pivot rows: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var synced []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("Failed to scan pivot row: %v", err)
		}
		synced = append(synced, id)
	}
	if len(synced) != 2 || synced[0] != 2 || synced[1] != 3 {
		t.Fatalf("Expected synced roles [2 3], got %v", synced)
	}

	if err := assoc.Detach(uint(2)); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if count := assoc.Count(); count != 1 {
		t.Fatalf("Expected count 1 after detach, got %d", count)
	}

	if err := assoc.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if count := assoc.Count(); count != 0 {
		t.Fatalf("Expected count 0 after clear, got %d", count)
	}
}

func TestManyToManyEagerLoading(t *testing.T) {
	db := setupManyToManyTestDB(t)
	if _, err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, 1), (1, 2)"); err != nil {
		t.Fatalf("Failed to insert pivot rows: %v", err)
	}

	type Role struct {
		ID   uint   `db:"id"`
		Name string `db:"name"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	q.table = "users"
	q.withRelations = []string{"Roles"}

	var users []User
	if err := q.Find(&users); err != nil {
		t.Fatalf("Find with many-to-many eager loading failed: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("Expected 2 users, got %d", len(users))
	}
	if len(users[0].Roles) != 2 {
		t.Fatalf("Expected first user to have 2 roles, got %d", len(users[0].Roles))
	}
	if users[0].Roles[0].Name == "" || users[0].Roles[1].Name == "" {
		t.Fatalf("Expected role names to be scanned, got %#v", users[0].Roles)
	}
	if len(users[1].Roles) != 0 {
		t.Fatalf("Expected second user to have no roles, got %d", len(users[1].Roles))
	}
}

func TestManyToManyEnsurePivotTable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	for _, statement := range []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT)",
		"INSERT INTO users (id, name) VALUES (1, 'John')",
		"INSERT INTO roles (id, name) VALUES (1, 'admin')",
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		ID   uint   `db:"id"`
		Name string `db:"name"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles;timestamps:true"`
	}

	user := User{ID: 1}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	assoc := q.Model(&user).Association("Roles")
	manyToMany, ok := assoc.(*association.ManyToMany)
	if !ok {
		t.Fatalf("Expected *association.ManyToMany, got %T", assoc)
	}

	if err := manyToMany.EnsurePivotTable(true, association.PivotColumn{Name: "assigned_by", Type: "VARCHAR(100)"}); err != nil {
		t.Fatalf("EnsurePivotTable failed: %v", err)
	}
	if err := manyToMany.EnsurePivotTable(true, association.PivotColumn{Name: "assigned_by", Type: "VARCHAR(100)"}); err != nil {
		t.Fatalf("second EnsurePivotTable failed: %v", err)
	}

	if err := manyToMany.AttachWithPivot(1, map[string]any{"assigned_by": "test"}); err != nil {
		t.Fatalf("AttachWithPivot after EnsurePivotTable failed: %v", err)
	}
	if count := manyToMany.Count(); count != 1 {
		t.Fatalf("Expected count 1, got %d", count)
	}

	var assignedBy string
	var createdAt any
	var updatedAt any
	if err := db.QueryRow("SELECT assigned_by, created_at, updated_at FROM user_roles WHERE user_id = 1 AND role_id = 1").Scan(&assignedBy, &createdAt, &updatedAt); err != nil {
		t.Fatalf("Failed to read generated pivot row: %v", err)
	}
	if assignedBy != "test" || createdAt == nil || updatedAt == nil {
		t.Fatalf("Unexpected pivot row metadata: assigned_by=%q created_at=%v updated_at=%v", assignedBy, createdAt, updatedAt)
	}
}

func TestManyToManyCustomStringKeys(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE accounts (uuid TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE groups (uuid TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE account_groups (account_uuid TEXT NOT NULL, group_uuid TEXT NOT NULL, PRIMARY KEY (account_uuid, group_uuid))",
		"INSERT INTO accounts (uuid, name) VALUES ('a1', 'Account')",
		"INSERT INTO groups (uuid, name) VALUES ('g1', 'Admins'), ('g2', 'Editors')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Group struct {
		UUID string
		Name string
	}
	type Account struct {
		UUID   string
		Name   string
		Groups []Group `db:"-" neat:"many_to_many:account_groups;foreignPivotKey:account_uuid;relatedPivotKey:group_uuid;localKey:uuid;relatedKey:uuid"`
	}

	account := Account{UUID: "a1"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	assoc := q.Model(&account).Association("Groups")
	if err := assoc.Attach("g1", "g2"); err != nil {
		t.Fatalf("Attach with string keys failed: %v", err)
	}

	var groups []Group
	if err := assoc.Find(&groups); err != nil {
		t.Fatalf("Find with string keys failed: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("Expected 2 groups, got %d", len(groups))
	}

	if err := assoc.Sync([]string{"g2"}); err != nil {
		t.Fatalf("Sync with string keys failed: %v", err)
	}
	if count := assoc.Count(); count != 1 {
		t.Fatalf("Expected count 1 after sync, got %d", count)
	}
}

func TestManyToManyLazyLoadingAndConstraint(t *testing.T) {
	db := setupManyToManyTestDB(t)
	if _, err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, 1), (1, 2)"); err != nil {
		t.Fatalf("Failed to insert pivot rows: %v", err)
	}

	type Role struct {
		ID   uint   `db:"id"`
		Name string `db:"name"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{ID: 1, Name: "John"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Load(&user, "Roles", func(relation orm.Query) orm.Query {
		return relation.Where("name = ?", "editor")
	}); err != nil {
		t.Fatalf("Load with constraint failed: %v", err)
	}
	if len(user.Roles) != 1 || user.Roles[0].Name != "editor" {
		t.Fatalf("Expected only editor role, got %#v", user.Roles)
	}
}
