package query

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	"github.com/dracory/neat/database/association"
	dbdriver "github.com/dracory/neat/database/driver"
	"github.com/dracory/neat/database/soft_delete"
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

type manyToManyScopedRole struct {
	soft_delete.SoftDeletes
	ID   uint   `db:"id"`
	Name string `db:"name"`
}

func (*manyToManyScopedRole) TableName() string { return "roles" }

func (*manyToManyScopedRole) GlobalScopes() []func(orm.Query) orm.Query {
	return []func(orm.Query) orm.Query{
		func(q orm.Query) orm.Query { return q.Where("name != ?", "hidden") },
	}
}

type manyToManyScopedUser struct {
	ID    uint                   `db:"id"`
	Name  string                 `db:"name"`
	Roles []manyToManyScopedRole `db:"-" neat:"many_to_many:user_roles;foreignPivotKey:user_id;relatedPivotKey:role_id"`
}

func TestManyToManyOrConstraintsRemainPivotScoped(t *testing.T) {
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
		return relation.Where("name = ?", "editor").OrWhere("name = ?", "viewer")
	}); err != nil {
		t.Fatalf("Load with OR constraint failed: %v", err)
	}
	if len(user.Roles) != 1 || user.Roles[0].Name != "editor" {
		t.Fatalf("OR constraint escaped pivot scope, got %#v", user.Roles)
	}

	var roles []Role
	assoc := q.Model(&user).Association("Roles")
	if err := assoc.Find(&roles, "name = ? OR name = ?", "editor", "viewer"); err != nil {
		t.Fatalf("association Find with OR condition failed: %v", err)
	}
	if len(roles) != 1 || roles[0].Name != "editor" {
		t.Fatalf("direct OR condition escaped pivot scope, got %#v", roles)
	}

	var simpleRoles []Role
	if err := assoc.Find(&simpleRoles, "name = ?", "editor"); err != nil {
		t.Fatalf("association Find with one simple condition failed: %v", err)
	}
	if len(simpleRoles) != 1 || simpleRoles[0].Name != "editor" {
		t.Fatalf("simple condition returned %#v", simpleRoles)
	}
}

func TestManyToManyTransactionRelationLoading(t *testing.T) {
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

	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Transaction(func(tx orm.Query) error {
		user := User{ID: 1, Name: "John"}
		if err := tx.Model(&user).Association("Roles").Attach(1); err != nil {
			return err
		}

		var users []User
		if err := tx.Model(&User{}).With("Roles").Find(&users); err != nil {
			return err
		}
		if len(users) == 0 || len(users[0].Roles) != 1 || users[0].Roles[0].Name != "admin" {
			t.Fatalf("eager load inside transaction did not see uncommitted pivot row: %#v", users)
		}

		lazyUser := User{ID: 1, Name: "John"}
		if err := tx.Load(&lazyUser, "Roles"); err != nil {
			return err
		}
		if len(lazyUser.Roles) != 1 || lazyUser.Roles[0].Name != "admin" {
			t.Fatalf("lazy load inside transaction did not see uncommitted pivot row: %#v", lazyUser.Roles)
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction failed: %v", err)
	}
}

func TestManyToManyAppliesSoftDeletesAndGlobalScopes(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	deletedAt := time.Now().UTC().Format("2006-01-02 15:04:05")
	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT, soft_deleted_at DATETIME)",
		"CREATE TABLE user_roles (user_id INTEGER NOT NULL, role_id INTEGER NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id, name) VALUES (1, 'John')",
		"INSERT INTO roles (id, name, soft_deleted_at) VALUES (1, 'admin', NULL), (2, 'editor', '" + deletedAt + "'), (3, 'hidden', NULL)",
		"INSERT INTO user_roles (user_id, role_id) VALUES (1, 1), (1, 2), (1, 3)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup %q: %v", statement, err)
		}
	}

	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	user := manyToManyScopedUser{ID: 1, Name: "John"}

	var direct []manyToManyScopedRole
	if err := q.Model(&user).Association("Roles").Find(&direct); err != nil {
		t.Fatalf("direct association Find failed: %v", err)
	}
	if len(direct) != 1 || direct[0].Name != "admin" {
		t.Fatalf("direct association did not apply soft deletes/global scopes: %#v", direct)
	}

	if err := q.Load(&user, "Roles"); err != nil {
		t.Fatalf("lazy relation load failed: %v", err)
	}
	if len(user.Roles) != 1 || user.Roles[0].Name != "admin" {
		t.Fatalf("lazy relation did not apply soft deletes/global scopes: %#v", user.Roles)
	}

	eagerQuery := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	eagerQuery = eagerQuery.Table("users").(*Query)
	eagerQuery.withRelations = []string{"Roles"}
	var users []manyToManyScopedUser
	if err := eagerQuery.Find(&users); err != nil {
		t.Fatalf("eager relation load failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Roles) != 1 || users[0].Roles[0].Name != "admin" {
		t.Fatalf("eager relation did not apply soft deletes/global scopes: %#v", users)
	}
}

func TestManyToManyCustomMappedKeyColumn(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE accounts (account_code TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (role_code TEXT PRIMARY KEY, name TEXT)",
		"CREATE TABLE account_roles (account_code TEXT NOT NULL, role_code TEXT NOT NULL, PRIMARY KEY (account_code, role_code))",
		"INSERT INTO accounts (account_code, name) VALUES ('a1', 'Account')",
		"INSERT INTO roles (role_code, name) VALUES ('r1', 'Admin')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		ExternalID string `neat:"column:role_code"`
		Name       string `db:"name"`
	}
	type Account struct {
		ExternalID string `neat:"column:account_code"`
		Name       string `db:"name"`
		Roles      []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_code;relatedPivotKey:role_code;localKey:account_code;relatedKey:role_code"`
	}

	account := Account{ExternalID: "a1"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	assoc := q.Model(&account).Association("Roles")
	if err := assoc.Attach(&Role{ExternalID: "r1"}); err != nil {
		t.Fatalf("Attach with mapped key columns failed: %v", err)
	}
	if count := assoc.Count(); count != 1 {
		t.Fatalf("Expected count 1, got %d", count)
	}
}

func TestManyToManySyncUsesDatabaseKeyEquality(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE accounts (code TEXT COLLATE NOCASE PRIMARY KEY)",
		"CREATE TABLE roles (code TEXT PRIMARY KEY)",
		"CREATE TABLE account_roles (account_code TEXT COLLATE NOCASE NOT NULL, role_code TEXT COLLATE NOCASE NOT NULL, PRIMARY KEY (account_code, role_code))",
		"INSERT INTO accounts (code) VALUES ('Acme')",
		"INSERT INTO roles (code) VALUES ('Editor')",
		"INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', 'Editor')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		Code string `db:"code"`
	}
	type Account struct {
		Code  string `db:"code"`
		Roles []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_code;relatedPivotKey:role_code;localKey:code;relatedKey:code"`
	}

	account := Account{Code: "acme"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	assoc := q.Model(&account).Association("Roles")
	if err := assoc.Sync("editor"); err != nil {
		t.Fatalf("Sync with case-insensitive key failed: %v", err)
	}
	if count := assoc.Count(); count != 1 {
		t.Fatalf("Expected case-insensitive matching pivot row to be retained, got count %d", count)
	}
	var storedCode string
	if err := db.QueryRow("SELECT code FROM accounts").Scan(&storedCode); err != nil {
		t.Fatalf("Failed to read parent key: %v", err)
	}
	if storedCode != "Acme" {
		t.Fatalf("Sync rewrote the parent key to %q", storedCode)
	}
}

func TestManyToManySyncAcquiresWriteLockBeforePivotChanges(t *testing.T) {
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
	q.EnableQueryLog()
	if err := q.Model(&user).Association("Roles").Sync(1); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	logs := q.GetQueryLog()
	if len(logs) == 0 {
		t.Fatalf("expected sync queries to be logged")
	}
	first := logs[0].Query
	if !strings.Contains(strings.ToUpper(first), "DELETE FROM USER_ROLES WHERE 1 = 0") {
		t.Fatalf("expected sync to acquire a zero-row pivot write lock first, got %q", first)
	}
}

func TestManyToManyFindWithComputedRelatedField(t *testing.T) {
	db := setupManyToManyTestDB(t)
	if _, err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, 1)"); err != nil {
		t.Fatalf("Failed to insert pivot row: %v", err)
	}

	type Role struct {
		ID          uint   `db:"id"`
		Name        string `db:"name"`
		MemberCount int
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{ID: 1}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	var roles []Role
	if err := q.Model(&user).Association("Roles").Find(&roles); err != nil {
		t.Fatalf("Find with computed related field failed: %v", err)
	}
	if len(roles) != 1 || roles[0].Name != "admin" {
		t.Fatalf("Unexpected roles: %#v", roles)
	}
}

func TestManyToManyExplicitKeyTagPrecedesIgnoredFallback(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE accounts (id TEXT PRIMARY KEY)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE account_roles (account_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (account_id, role_id))",
		"INSERT INTO accounts (id) VALUES ('real')",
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
	type Account struct {
		ID       string `db:"-"`
		RecordID string `db:"id"`
		Roles    []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_id;relatedPivotKey:role_id"`
	}

	account := Account{ID: "transient", RecordID: "real"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Model(&account).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	var parentID string
	if err := db.QueryRow("SELECT account_id FROM account_roles WHERE role_id = 'r1'").Scan(&parentID); err != nil {
		t.Fatalf("Failed to read pivot row: %v", err)
	}
	if parentID != "real" {
		t.Fatalf("explicit key tag lost to ignored fallback, wrote parent %q", parentID)
	}

	loaded := Account{ID: "transient", RecordID: "real"}
	if err := q.Load(&loaded, "Roles"); err != nil {
		t.Fatalf("Load with explicit key tag failed: %v", err)
	}
	if len(loaded.Roles) != 1 || loaded.Roles[0].ID != "r1" {
		t.Fatalf("relation load used the wrong parent key, got %#v", loaded.Roles)
	}

	var eagerAccounts []Account
	if err := q.Model(&Account{}).With("Roles").Find(&eagerAccounts); err != nil {
		t.Fatalf("eager Find with explicit key tag failed: %v", err)
	}
	if len(eagerAccounts) != 1 || len(eagerAccounts[0].Roles) != 1 || eagerAccounts[0].Roles[0].ID != "r1" {
		t.Fatalf("eager relation load used the wrong scanned parent key, got %#v", eagerAccounts)
	}
	if eagerAccounts[0].RecordID != "real" {
		t.Fatalf("explicitly mapped key was not scanned into RecordID: %#v", eagerAccounts[0])
	}
}

func TestManyToManyOrConstraintsQuoteReservedColumns(t *testing.T) {
	db := setupManyToManyTestDB(t)
	if _, err := db.Exec(`ALTER TABLE roles ADD COLUMN "order" INTEGER`); err != nil {
		t.Fatalf("Failed to add reserved column: %v", err)
	}
	if _, err := db.Exec(`UPDATE roles SET "order" = id`); err != nil {
		t.Fatalf("Failed to populate reserved column: %v", err)
	}
	if _, err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, 1), (1, 2)"); err != nil {
		t.Fatalf("Failed to insert pivot rows: %v", err)
	}

	type Role struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Order int    `db:"order"`
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{ID: 1, Name: "John"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Load(&user, "Roles", func(relation orm.Query) orm.Query {
		return relation.Where("order = ?", 2).OrWhere("order = ?", 3)
	}); err != nil {
		t.Fatalf("Load with reserved-column OR constraint failed: %v", err)
	}
	if len(user.Roles) != 1 || user.Roles[0].Name != "editor" {
		t.Fatalf("reserved-column OR constraint escaped pivot scope, got %#v", user.Roles)
	}
}

func TestManyToManyMembershipClausesChunkOracleInLists(t *testing.T) {
	q := &Query{driver: dbdriver.NewOracle()}
	values := make([]any, 1001)
	for i := range values {
		values[i] = i + 1
	}
	clauses := manyToManyMembershipClauses(q, "role_id", values)
	if len(clauses) != 2 {
		t.Fatalf("Expected two membership clauses, got %d", len(clauses))
	}
	if clauses[0]._type != "and" || clauses[1]._type != "or" || !strings.HasPrefix(clauses[0].query, "( ") || !strings.HasSuffix(clauses[1].query, ")") {
		t.Fatalf("Unexpected membership clause shape: %#v", clauses)
	}
}

func TestManyToManyFindIgnoresUnexportedWildcardFields(t *testing.T) {
	db := setupManyToManyTestDB(t)
	if _, err := db.Exec("ALTER TABLE roles ADD COLUMN internal_note TEXT"); err != nil {
		t.Fatalf("Failed to add private-field column: %v", err)
	}
	if _, err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, 1)"); err != nil {
		t.Fatalf("Failed to insert pivot row: %v", err)
	}

	type Role struct {
		ID           uint   `db:"id"`
		Name         string `db:"name"`
		internalNote *string
	}
	type User struct {
		ID    uint   `db:"id"`
		Name  string `db:"name"`
		Roles []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{ID: 1, Name: "John"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	var roles []Role
	if err := q.Model(&user).Association("Roles").Find(&roles); err != nil {
		t.Fatalf("Find with an unexported wildcard field failed: %v", err)
	}
	if len(roles) != 1 || roles[0].Name != "admin" || roles[0].internalNote != nil {
		t.Fatalf("Unexpected roles after private-field scan: %#v", roles)
	}
}

func TestManyToManyJSONHiddenKeyRemainsDatabaseKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE accounts (id TEXT PRIMARY KEY)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE account_roles (account_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (account_id, role_id))",
		"INSERT INTO accounts (id) VALUES ('a1')",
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
	type Account struct {
		ID    string `json:"-"`
		Roles []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_id;relatedPivotKey:role_id"`
	}

	account := Account{ID: "a1"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Model(&account).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach with json-hidden key failed: %v", err)
	}

	var accounts []Account
	if err := q.Model(&Account{}).With("Roles").Find(&accounts); err != nil {
		t.Fatalf("eager Find with json-hidden key failed: %v", err)
	}
	if len(accounts) != 1 || accounts[0].ID != "a1" || len(accounts[0].Roles) != 1 || accounts[0].Roles[0].ID != "r1" {
		t.Fatalf("json-hidden key did not round trip through scanning and eager loading: %#v", accounts)
	}
}

func TestManyToManyIgnoredEmbeddedPointerDoesNotOverrideKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id TEXT PRIMARY KEY)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id) VALUES ('u1'), ('u2')",
		"INSERT INTO roles (id) VALUES ('r1')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Cached struct {
		ID string `db:"id"`
	}
	type Role struct {
		ID string `db:"id"`
	}
	type User struct {
		*Cached  `db:"-"`
		RecordID string `db:"id"`
		Roles    []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{Cached: &Cached{ID: "u2"}, RecordID: "u1"}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Model(&user).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach with ignored embedded pointer failed: %v", err)
	}
	var parentID string
	if err := db.QueryRow("SELECT user_id FROM user_roles WHERE role_id = 'r1'").Scan(&parentID); err != nil {
		t.Fatalf("Failed to read pivot row: %v", err)
	}
	if parentID != "u1" {
		t.Fatalf("ignored embedded pointer overrode the explicit parent key, wrote %q", parentID)
	}
}

func TestManyToManyEmbeddedSQLValueKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id TEXT PRIMARY KEY)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id) VALUES ('u1')",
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
		sql.NullString `db:"id"`
		Roles          []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	user := User{NullString: sql.NullString{String: "u1", Valid: true}}
	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	if err := q.Model(&user).Association("Roles").Attach("r1"); err != nil {
		t.Fatalf("Attach with embedded SQL value key failed: %v", err)
	}

	var users []User
	if err := q.Model(&User{}).With("Roles").Find(&users); err != nil {
		t.Fatalf("eager Find with embedded SQL value key failed: %v", err)
	}
	if len(users) != 1 || users[0].String != "u1" || len(users[0].Roles) != 1 || users[0].Roles[0].ID != "r1" {
		t.Fatalf("embedded SQL value key did not round trip through eager loading: %#v", users)
	}
}

func TestManyToManyIgnoredEmbeddedValueDoesNotCaptureScannedKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	statements := []string{
		"CREATE TABLE users (id TEXT PRIMARY KEY)",
		"CREATE TABLE roles (id TEXT PRIMARY KEY)",
		"CREATE TABLE user_roles (user_id TEXT NOT NULL, role_id TEXT NOT NULL, PRIMARY KEY (user_id, role_id))",
		"INSERT INTO users (id) VALUES ('u1')",
		"INSERT INTO roles (id) VALUES ('r1')",
		"INSERT INTO user_roles (user_id, role_id) VALUES ('u1', 'r1')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Cached struct {
		ID string `db:"id"`
	}
	type Role struct {
		ID string `db:"id"`
	}
	type User struct {
		Cached   `db:"-"`
		RecordID string `db:"id"`
		Roles    []Role `db:"-" neat:"many_to_many:user_roles"`
	}

	q := NewQuery(context.Background(), db, dbdriver.NewSQLite(), "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Roles").Find(&users); err != nil {
		t.Fatalf("eager Find with ignored embedded value failed: %v", err)
	}
	if len(users) != 1 || users[0].RecordID != "u1" || len(users[0].Roles) != 1 || users[0].Roles[0].ID != "r1" {
		t.Fatalf("ignored embedded value captured the scanned key or relationships were missing: %#v", users)
	}
	if users[0].ID != "" {
		t.Fatalf("ignored embedded value was populated despite db ignore: %#v", users[0].Cached)
	}
}
