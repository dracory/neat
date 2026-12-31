package query

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dracory/neat/contracts/database/orm"
	neatdriver "github.com/dracory/neat/database/driver"
	_ "modernc.org/sqlite"
)

func TestEagerLoadingWithSingleRelation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Test Post', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}

	type User struct {
		ID   int
		Name string
	}

	type Post struct {
		ID     int
		Title  string
		UserID int
		User   *User
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "posts"
	q.withRelations = []string{"User"}

	posts := []Post{}
	err = q.Get(&posts)
	if err != nil {
		t.Fatalf("Get with eager loading failed: %v", err)
	}

	if len(posts) != 1 {
		t.Errorf("Expected 1 post, got %d", len(posts))
	}

	if posts[0].User == nil {
		t.Error("Expected User to be loaded via eager loading")
	}

	if posts[0].User.Name != "John Doe" {
		t.Errorf("Expected user name 'John Doe', got '%s'", posts[0].User.Name)
	}
}

func TestEagerLoadingWithMultipleRelations(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE comments (id INTEGER PRIMARY KEY, text TEXT, post_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create comments table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Test Post', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}
	_, err = db.Exec("INSERT INTO comments (id, text, post_id) VALUES (1, 'Test Comment', 1)")
	if err != nil {
		t.Fatalf("Failed to insert comment: %v", err)
	}

	type User struct {
		ID   int
		Name string
	}

	type Comment struct {
		ID     int
		Text   string
		PostID int
	}

	type Post struct {
		ID       int
		Title    string
		UserID   int
		User     *User
		Comments []Comment
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "posts"
	q.withRelations = []string{"User", "Comments"}

	posts := []Post{}
	err = q.Get(&posts)
	if err != nil {
		t.Fatalf("Get with multiple eager loading failed: %v", err)
	}

	if len(posts) != 1 {
		t.Errorf("Expected 1 post, got %d", len(posts))
	}

	if posts[0].User == nil {
		t.Error("Expected User to be loaded via eager loading")
	}

	if len(posts[0].Comments) == 0 {
		t.Error("Expected Comments to be loaded via eager loading")
	}
}

func TestEagerLoadingWithWhereClause(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, status TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name, status) VALUES (1, 'John Doe', 'active')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO users (id, name, status) VALUES (2, 'Jane Doe', 'inactive')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Test Post', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}

	type User struct {
		ID     int
		Name   string
		Status string
	}

	type Post struct {
		ID     int
		Title  string
		UserID int
		User   *User
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "posts"
	q.withRelations = []string{"User"}
	q.relationConstraints = map[string]func(orm.Query) orm.Query{
		"User": func(q orm.Query) orm.Query {
			return q.Where("status = ?", "active")
		},
	}

	posts := []Post{}
	err = q.Get(&posts)
	if err != nil {
		t.Fatalf("Get with eager loading and constraint failed: %v", err)
	}

	if len(posts) != 1 {
		t.Errorf("Expected 1 post, got %d", len(posts))
	}

	if posts[0].User == nil {
		t.Error("Expected User to be loaded via eager loading")
	}

	if posts[0].User.Status != "active" {
		t.Errorf("Expected user status 'active', got '%s'", posts[0].User.Status)
	}
}

func TestEagerLoadingWithNoMatchingRelation(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data - post with non-existent user
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Test Post', 999)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}

	type User struct {
		ID   int
		Name string
	}

	type Post struct {
		ID     int
		Title  string
		UserID int
		User   *User
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "posts"
	q.withRelations = []string{"User"}

	posts := []Post{}
	err = q.Get(&posts)
	if err != nil {
		t.Fatalf("Get with eager loading failed: %v", err)
	}

	if len(posts) != 1 {
		t.Errorf("Expected 1 post, got %d", len(posts))
	}

	// User should be nil when no matching relation exists
	if posts[0].User != nil {
		t.Error("Expected User to be nil when no matching relation exists")
	}
}

func TestEagerLoadingWithFirst(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Test Post', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}

	type User struct {
		ID   int
		Name string
	}

	type Post struct {
		ID     int
		Title  string
		UserID int
		User   *User
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "posts"
	q.withRelations = []string{"User"}

	var post Post
	err = q.First(&post)
	if err != nil {
		t.Fatalf("First with eager loading failed: %v", err)
	}

	if post.User == nil {
		t.Error("Expected User to be loaded via eager loading with First")
	}

	if post.User.Name != "John Doe" {
		t.Errorf("Expected user name 'John Doe', got '%s'", post.User.Name)
	}
}

func TestWithCountIntegration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Post 1', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post 1: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (2, 'Post 2', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post 2: %v", err)
	}

	type User struct {
		ID         int
		Name       string
		PostsCount int
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "users"
	q = q.WithCount("Posts").(*Query)

	var users = []User{}
	err = q.Get(&users)
	if err != nil {
		t.Fatalf("Get with WithCount failed: %v", err)
	}

	if len(users) != 1 {
		t.Errorf("Expected 1 user, got %d", len(users))
	}

	if users[0].PostsCount != 2 {
		t.Errorf("Expected PostsCount 2, got %d", users[0].PostsCount)
	}
}

func TestWithExistsIntegration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (2, 'Jane Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user 2: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id) VALUES (1, 'Post 1', 1)")
	if err != nil {
		t.Fatalf("Failed to insert post: %v", err)
	}

	type User struct {
		ID          int
		Name        string
		PostsExists bool
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "users"
	q = q.WithExists("Posts").(*Query)

	var users = []User{}
	err = q.Get(&users)
	if err != nil {
		t.Fatalf("Get with WithExists failed: %v", err)
	}

	if len(users) != 2 {
		t.Errorf("Expected 2 users, got %d", len(users))
	}

	// User 1 has posts, User 2 does not
	if users[0].PostsExists != true {
		t.Errorf("Expected PostsExists true for user 1, got %v", users[0].PostsExists)
	}
	if users[1].PostsExists != false {
		t.Errorf("Expected PostsExists false for user 2, got %v", users[1].PostsExists)
	}
}

func TestWithCountWithConstraintIntegration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Create tables
	_, err = db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	_, err = db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER, published INTEGER)")
	if err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}

	// Insert test data
	_, err = db.Exec("INSERT INTO users (id, name) VALUES (1, 'John Doe')")
	if err != nil {
		t.Fatalf("Failed to insert user: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id, published) VALUES (1, 'Published Post', 1, 1)")
	if err != nil {
		t.Fatalf("Failed to insert published post: %v", err)
	}
	_, err = db.Exec("INSERT INTO posts (id, title, user_id, published) VALUES (2, 'Draft Post', 1, 0)")
	if err != nil {
		t.Fatalf("Failed to insert draft post: %v", err)
	}

	type User struct {
		ID         int
		Name       string
		PostsCount int
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.table = "users"
	q = q.WithCount("Posts", func(q orm.Query) orm.Query {
		return q.Where("published = ?", 1)
	}).(*Query)

	var users = []User{}
	err = q.Get(&users)
	if err != nil {
		t.Fatalf("Get with WithCount and constraint failed: %v", err)
	}

	if len(users) != 1 {
		t.Errorf("Expected 1 user, got %d", len(users))
	}

	// Should only count published posts
	if users[0].PostsCount != 1 {
		t.Errorf("Expected PostsCount 1, got %d", users[0].PostsCount)
	}
}

type relationCustomPost struct {
	ID                   int
	RelationCustomUserID int
	DeletedAt            sql.NullTime
}

func (relationCustomPost) TableName() string { return "custom_relation_posts" }
func (p *relationCustomPost) SoftDeletedAtColumn() string {
	return "deleted_at"
}

type relationCustomProfile struct {
	ID                   int
	Bio                  string
	RelationCustomUserID int
}

func (relationCustomProfile) TableName() string { return "custom_relation_profiles" }

type relationCustomUser struct {
	ID          int
	Name        string
	Posts       []relationCustomPost
	Profile     *relationCustomProfile
	PostsCount  int
	PostsExists bool
}

type relationEmployee struct {
	ID                 int
	RelationEmployeeID sql.NullInt64
	Reports            []relationEmployee
	ReportsCount       int
	ReportsExists      bool
}

func (relationEmployee) TableName() string { return "employees" }

type relationCaseUser struct {
	ID   string
	Name string
}

func (relationCaseUser) TableName() string { return "case_users" }

type relationCasePost struct {
	ID     int
	UserID string
	User   *relationCaseUser
}

func (relationCasePost) TableName() string { return "case_posts" }

type relationNumericUser struct {
	ID    int
	Posts []relationNumericPost
}

func (relationNumericUser) TableName() string { return "numeric_users" }

type relationNumericPost struct {
	ID                    int
	RelationNumericUserID int
}

func (relationNumericPost) TableName() string { return "numeric_posts" }

func TestEagerLoadingNestedRelationsAreBatched(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)",
		"CREATE TABLE comments (id INTEGER PRIMARY KEY, body TEXT, post_id INTEGER)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}
	for i := 1; i <= 100; i++ {
		if _, err := db.Exec("INSERT INTO users (id, name) VALUES (?, ?)", i, "user"); err != nil {
			t.Fatalf("Failed to insert user: %v", err)
		}
		if _, err := db.Exec("INSERT INTO posts (id, title, user_id) VALUES (?, ?, ?)", i, "post", i); err != nil {
			t.Fatalf("Failed to insert post: %v", err)
		}
		if _, err := db.Exec("INSERT INTO comments (id, body, post_id) VALUES (?, ?, ?)", i, "comment", i); err != nil {
			t.Fatalf("Failed to insert comment: %v", err)
		}
	}

	type Comment struct {
		ID     int
		Body   string
		PostID int
	}
	type Post struct {
		ID       int
		Title    string
		UserID   int
		Comments []Comment
	}
	type User struct {
		ID    int
		Name  string
		Posts []Post
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []User
	if err := q.Model(&User{}).With("Posts.Comments").Find(&users); err != nil {
		t.Fatalf("nested eager loading failed: %v", err)
	}
	if len(users) != 100 {
		t.Fatalf("expected 100 users, got %d", len(users))
	}
	if len(users[0].Posts) != 1 || len(users[0].Posts[0].Comments) != 1 {
		t.Fatalf("nested relations were not loaded: %+v", users[0])
	}
	if got := len(q.GetQueryLog()); got != 3 {
		t.Fatalf("expected exactly 3 queries for nested eager loading, got %d: %#v", got, q.GetQueryLog())
	}
}

func TestEagerLoadingSplitsLargeKeyBatches(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	if _, err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("Failed to create users table: %v", err)
	}
	if _, err := db.Exec("CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)"); err != nil {
		t.Fatalf("Failed to create posts table: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("Failed to begin setup transaction: %v", err)
	}
	for i := 1; i <= 501; i++ {
		if _, err := tx.Exec("INSERT INTO users (id) VALUES (?)", i); err != nil {
			_ = tx.Rollback()
			t.Fatalf("Failed to insert user: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Failed to commit setup transaction: %v", err)
	}

	type Post struct {
		ID     int
		UserID int
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []User
	if err := q.Model(&User{}).With("Posts").Find(&users); err != nil {
		t.Fatalf("batched eager loading failed: %v", err)
	}
	if len(users) != 501 {
		t.Fatalf("expected 501 users, got %d", len(users))
	}
	logs := q.GetQueryLog()
	if len(logs) != 3 {
		t.Fatalf("expected parent query plus two key-batch relation queries, got %d: %#v", len(logs), logs)
	}
	if got1, got2 := strings.Count(logs[1].Query, "?"), strings.Count(logs[2].Query, "?"); got1 != 500 || got2 != 1 {
		t.Fatalf("expected key batches of 500 and 1 placeholders, got %d and %d", got1, got2)
	}
}

func TestEagerLoadingMatchesSQLiteTimestampKeys(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id DATETIME PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id DATETIME)",
		"INSERT INTO users (id) VALUES ('2026-10-03 05:42:45')",
		"INSERT INTO posts (id, user_id) VALUES (1, '2026-10-03 05:42:45')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID     int
		UserID time.Time
	}
	type User struct {
		ID    time.Time
		Posts []Post
	}
	q := NewQuery(context.Background(), db, neatdriver.NewSQLite(), "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts").Find(&users); err != nil {
		t.Fatalf("timestamp-key eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 {
		t.Fatalf("timestamp-key relation was not attached: %+v", users)
	}
}

func TestEagerLoadingConstraintJoinColumnsRemainSelected(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"CREATE TABLE captions (post_id INTEGER, caption TEXT)",
		"INSERT INTO users (id) VALUES (1)",
		"INSERT INTO posts (id, user_id) VALUES (1, 1)",
		"INSERT INTO captions (post_id, caption) VALUES (1, 'joined caption')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID      int
		UserID  int
		Caption string
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	err = q.Model(&User{}).With("Posts", func(q orm.Query) orm.Query {
		return q.LeftJoin("captions ON captions.post_id = posts.id")
	}).Find(&users)
	if err != nil {
		t.Fatalf("joined eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Posts[0].Caption != "joined caption" {
		t.Fatalf("joined caption was not scanned: %+v", users)
	}
}

func TestWithAcceptsMultipleRelationNames(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"CREATE TABLE profiles (id INTEGER PRIMARY KEY, bio TEXT, user_id INTEGER)",
		"INSERT INTO users (id, name) VALUES (1, 'user')",
		"INSERT INTO posts (id, user_id) VALUES (1, 1)",
		"INSERT INTO profiles (id, bio, user_id) VALUES (1, 'bio', 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID     int
		UserID int
	}
	type Profile struct {
		ID     int
		Bio    string
		UserID int
	}
	type User struct {
		ID      int
		Name    string
		Posts   []Post
		Profile *Profile
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts", "Profile").Find(&users); err != nil {
		t.Fatalf("With with multiple relation names failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Profile == nil || users[0].Profile.Bio != "bio" {
		t.Fatalf("multiple relations were not loaded: %+v", users)
	}
}

func TestEagerLoadingRejectsUnknownRelations(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("Failed test setup: %v", err)
	}

	type User struct {
		ID int
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	err = q.Model(&User{}).With("Missing").Find(&users)
	if err == nil {
		t.Fatal("expected unknown relation to return an error")
	}
	if !strings.Contains(err.Error(), "relation Missing not found") {
		t.Fatalf("unexpected unknown-relation error: %v", err)
	}
}

func TestEagerLoadingReturnsRelationQueryErrors(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("Failed test setup: %v", err)
	}
	if _, err := db.Exec("INSERT INTO users (id) VALUES (1)"); err != nil {
		t.Fatalf("Failed test setup: %v", err)
	}

	type Post struct {
		ID     int
		UserID int
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts").Find(&users); err == nil {
		t.Fatal("expected missing posts table to return an error")
	}
}

func TestEagerLoadingExcludesSoftDeletedRelations(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE relation_custom_users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE custom_relation_posts (id INTEGER PRIMARY KEY, relation_custom_user_id INTEGER, deleted_at DATETIME)",
		"INSERT INTO relation_custom_users (id, name) VALUES (1, 'u1')",
		"INSERT INTO custom_relation_posts (id, relation_custom_user_id, deleted_at) VALUES (1, 1, NULL), (2, 1, '2024-01-01 00:00:00')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []relationCustomUser
	if err := q.Table("relation_custom_users").With("Posts").Find(&users); err != nil {
		t.Fatalf("soft-delete eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Posts[0].ID != 1 {
		t.Fatalf("soft-deleted relation rows were not excluded: %+v", users)
	}
	logs := q.GetQueryLog()
	if len(logs) != 2 || !strings.Contains(logs[1].Query, "deleted_at IS NULL") {
		t.Fatalf("relation query did not apply soft-delete filtering: %#v", logs)
	}
}

func TestEagerLoadingRelationConstraintsRemainGrouped(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER, published INTEGER)",
		"INSERT INTO users (id) VALUES (1), (2)",
		"INSERT INTO posts (id, user_id, published) VALUES (1, 1, 0), (2, 2, 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID        int
		UserID    int
		Published int
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []User
	err = q.Model(&User{}).With("Posts", func(q orm.Query) orm.Query {
		return q.Where("published = ?", 0).OrWhere("published = ?", 9)
	}).Find(&users)
	if err != nil {
		t.Fatalf("constrained eager loading failed: %v", err)
	}
	if len(users) != 2 || len(users[0].Posts) != 1 || len(users[1].Posts) != 0 {
		t.Fatalf("constraint was not applied per parent: %+v", users)
	}
	logs := q.GetQueryLog()
	if len(logs) != 2 || !strings.Contains(logs[1].Query, "WHERE (") {
		t.Fatalf("constraint expression was not grouped: %#v", logs)
	}
}

func TestEagerLoadingTrueHasOneUsesRelationTableName(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE relation_custom_users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE custom_relation_profiles (id INTEGER PRIMARY KEY, bio TEXT, relation_custom_user_id INTEGER)",
		"INSERT INTO relation_custom_users (id, name) VALUES (1, 'user')",
		"INSERT INTO custom_relation_profiles (id, bio, relation_custom_user_id) VALUES (1, 'bio', 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []relationCustomUser
	if err := q.Table("relation_custom_users").With("Profile").Find(&users); err != nil {
		t.Fatalf("true has-one eager loading failed: %v", err)
	}
	if len(users) != 1 || users[0].Profile == nil || users[0].Profile.Bio != "bio" {
		t.Fatalf("true has-one relation was not loaded: %+v", users)
	}
}

func TestEagerLoadingLimitedConstraintStaysPerParent(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"INSERT INTO users (id) VALUES (1), (2)",
		"INSERT INTO posts (id, user_id) VALUES (1, 1), (2, 1), (3, 2), (4, 2)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID     int
		UserID int
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []User
	err = q.Model(&User{}).With("Posts", func(q orm.Query) orm.Query {
		return q.Order("id").Limit(1)
	}).Find(&users)
	if err != nil {
		t.Fatalf("limited eager loading failed: %v", err)
	}
	if len(users) != 2 || len(users[0].Posts) != 1 || users[0].Posts[0].ID != 1 || len(users[1].Posts) != 1 || users[1].Posts[0].ID != 3 {
		t.Fatalf("limit was not applied per parent: %+v", users)
	}
	if got := len(q.GetQueryLog()); got != 3 {
		t.Fatalf("expected initial query plus one limited relation query per parent, got %d", got)
	}
}

func TestBelongsToLimitedConstraintStaysPerParent(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"INSERT INTO users (id, name) VALUES (1, 'u1'), (2, 'u2')",
		"INSERT INTO posts (id, user_id) VALUES (1, 1), (2, 2)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type User struct {
		ID   int
		Name string
	}
	type Post struct {
		ID     int
		UserID int
		User   *User
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var posts []Post
	err = q.Model(&Post{}).With("User", func(q orm.Query) orm.Query {
		return q.Order("id").Limit(1)
	}).Find(&posts)
	if err != nil {
		t.Fatalf("limited belongs-to eager loading failed: %v", err)
	}
	if len(posts) != 2 || posts[0].User == nil || posts[1].User == nil {
		t.Fatalf("limit was not applied per parent: %+v", posts)
	}
	if posts[0].User.ID != 1 || posts[1].User.ID != 2 {
		t.Fatalf("unexpected belongs-to assignments: %+v", posts)
	}
	if got := len(q.GetQueryLog()); got != 3 {
		t.Fatalf("expected initial query plus one limited relation query per parent, got %d", got)
	}
}

func TestManyToManyEagerLoadingIsBatched(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE user_roles (user_id INTEGER, role_id INTEGER)",
		"INSERT INTO users (id, name) VALUES (1, 'u1'), (2, 'u2')",
		"INSERT INTO roles (id, name) VALUES (1, 'admin'), (2, 'editor')",
		"INSERT INTO user_roles (user_id, role_id) VALUES (1, 1), (1, 2), (2, 2)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		ID   int
		Name string
	}
	type User struct {
		ID    int
		Name  string
		Roles []Role `neat:"many_to_many:user_roles"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []User
	if err := q.Model(&User{}).With("Roles").Find(&users); err != nil {
		t.Fatalf("many-to-many eager loading failed: %v", err)
	}
	if len(users) != 2 || len(users[0].Roles) != 2 || len(users[1].Roles) != 1 || users[1].Roles[0].Name != "editor" {
		t.Fatalf("many-to-many rows were distributed incorrectly: %+v", users)
	}
	if got := len(q.GetQueryLog()); got != 3 {
		t.Fatalf("expected initial query plus one pivot and one related query, got %d: %#v", got, q.GetQueryLog())
	}
}

func TestEagerLoadingDoesNotRequireChildKeyFields(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, title TEXT, user_id INTEGER)",
		"INSERT INTO users (id, name) VALUES (1, 'u1')",
		"INSERT INTO posts (id, title, user_id) VALUES (1, 'p1', 1), (2, 'p2', 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID    int
		Title string
	}
	type User struct {
		ID    int
		Name  string
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts").Find(&users); err != nil {
		t.Fatalf("lightweight has-many eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 2 {
		t.Fatalf("lightweight has-many rows were not attached: %+v", users)
	}
}

func TestBelongsToEagerLoadingDoesNotRequireRelatedIDField(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"INSERT INTO users (id, name) VALUES (1, 'u1')",
		"INSERT INTO posts (id, user_id) VALUES (1, 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type User struct {
		Name string
	}
	type Post struct {
		ID     int
		UserID int
		User   *User
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var posts []Post
	if err := q.Model(&Post{}).With("User").Find(&posts); err != nil {
		t.Fatalf("lightweight belongs-to eager loading failed: %v", err)
	}
	if len(posts) != 1 || posts[0].User == nil || posts[0].User.Name != "u1" {
		t.Fatalf("lightweight belongs-to row was not attached: %+v", posts)
	}
}

func TestManyToManyEagerLoadingDoesNotRequireRelatedIDField(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE user_roles (user_id INTEGER, role_id INTEGER)",
		"INSERT INTO users (id) VALUES (1)",
		"INSERT INTO roles (id, name) VALUES (1, 'admin')",
		"INSERT INTO user_roles (user_id, role_id) VALUES (1, 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		Name string
	}
	type User struct {
		ID    int
		Roles []Role `neat:"many_to_many:user_roles"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Roles").Find(&users); err != nil {
		t.Fatalf("lightweight many-to-many eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Roles) != 1 || users[0].Roles[0].Name != "admin" {
		t.Fatalf("lightweight many-to-many row was not attached: %+v", users)
	}
}

func TestHasManyEagerLoadingUsesDatabaseKeyEquality(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id TEXT COLLATE NOCASE PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id TEXT COLLATE NOCASE)",
		"INSERT INTO users (id) VALUES ('acme')",
		"INSERT INTO posts (id, user_id) VALUES (1, 'Acme')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID     int
		UserID string
	}
	type User struct {
		ID    string
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts").Find(&users); err != nil {
		t.Fatalf("case-insensitive has-many eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 {
		t.Fatalf("case-insensitive has-many row was not attached: %+v", users)
	}
}

func TestManyToManyEagerLoadingUsesDatabaseKeyEquality(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE accounts (code TEXT COLLATE NOCASE PRIMARY KEY)",
		"CREATE TABLE roles (code TEXT COLLATE NOCASE PRIMARY KEY, name TEXT)",
		"CREATE TABLE account_roles (account_code TEXT COLLATE NOCASE NOT NULL, role_code TEXT COLLATE NOCASE NOT NULL)",
		"INSERT INTO accounts (code) VALUES ('acme')",
		"INSERT INTO roles (code, name) VALUES ('editor', 'Editor')",
		"INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', 'Editor'), ('Acme', 'editor')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		Code string `db:"code"`
		Name string `db:"name"`
	}
	type Account struct {
		Code  string `db:"code"`
		Roles []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_code;relatedPivotKey:role_code;localKey:code;relatedKey:code"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var accounts []Account
	if err := q.Model(&Account{}).With("Roles").Find(&accounts); err != nil {
		t.Fatalf("case-insensitive many-to-many eager loading failed: %v", err)
	}
	if len(accounts) != 1 || len(accounts[0].Roles) != 1 || accounts[0].Roles[0].Name != "Editor" {
		t.Fatalf("case-insensitive many-to-many row was not attached: %+v", accounts)
	}
}

func TestEagerLoadingDoesNotOverwriteModelColumn1(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER, column1 INTEGER)",
		"INSERT INTO users (id) VALUES (1)",
		"INSERT INTO posts (id, user_id, column1) VALUES (1, 1, 88)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID      int
		UserID  int
		Column1 int
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	err = q.Model(&User{}).With("Posts", func(q orm.Query) orm.Query {
		return q.Where("column1 = ?", 88)
	}).Find(&users)
	if err != nil {
		t.Fatalf("column1 eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Posts[0].Column1 != 88 {
		t.Fatalf("column1 was overwritten or filtered incorrectly: %+v", users)
	}
}

func TestManyToManyEagerLoadingPreservesDistinctJoinedRows(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE accounts (code TEXT COLLATE NOCASE PRIMARY KEY)",
		"CREATE TABLE roles (code TEXT COLLATE NOCASE PRIMARY KEY, name TEXT)",
		"CREATE TABLE role_translations (role_code TEXT COLLATE NOCASE, locale TEXT, label TEXT)",
		"CREATE TABLE account_roles (account_code TEXT COLLATE NOCASE NOT NULL, role_code TEXT COLLATE NOCASE NOT NULL)",
		"INSERT INTO accounts (code) VALUES ('acme')",
		"INSERT INTO roles (code, name) VALUES ('editor', 'Editor')",
		"INSERT INTO role_translations (role_code, locale, label) VALUES ('editor', 'en', 'Editor'), ('editor', 'fr', 'Éditeur')",
		"INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', 'Editor'), ('Acme', 'editor')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Role struct {
		Code   string `db:"code"`
		Name   string `db:"name"`
		Locale string `db:"locale"`
		Label  string `db:"label"`
	}
	type Account struct {
		Code  string `db:"code"`
		Roles []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_code;relatedPivotKey:role_code;localKey:code;relatedKey:code"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var accounts []Account
	err = q.Model(&Account{}).With("Roles", func(q orm.Query) orm.Query {
		return q.LeftJoin("role_translations ON role_translations.role_code = roles.code")
	}).Find(&accounts)
	if err != nil {
		t.Fatalf("joined many-to-many eager loading failed: %v", err)
	}
	if len(accounts) != 1 || len(accounts[0].Roles) != 2 {
		t.Fatalf("expected two distinct joined rows, got %+v", accounts)
	}
	locales := map[string]bool{}
	for _, role := range accounts[0].Roles {
		locales[role.Locale] = true
	}
	if !locales["en"] || !locales["fr"] {
		t.Fatalf("joined translation rows were not preserved: %+v", accounts[0].Roles)
	}
}

func TestBelongsToEagerLoadingAttachesEveryDatabaseEquivalentKey(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE case_users (id TEXT COLLATE NOCASE PRIMARY KEY, name TEXT)",
		"CREATE TABLE case_posts (id INTEGER PRIMARY KEY, user_id TEXT COLLATE NOCASE)",
		"INSERT INTO case_users (id, name) VALUES ('editor', 'Editor')",
		"INSERT INTO case_posts (id, user_id) VALUES (1, 'Editor'), (2, 'editor')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var posts []relationCasePost
	if err := q.Model(&relationCasePost{}).With("User").Find(&posts); err != nil {
		t.Fatalf("case-insensitive eager loading failed: %v", err)
	}
	if len(posts) != 2 || posts[0].User == nil || posts[1].User == nil {
		t.Fatalf("database-equivalent keys did not all receive the relation: %+v", posts)
	}
	if posts[0].User.ID != "editor" || posts[1].User.ID != "editor" {
		t.Fatalf("unexpected case-insensitive users: %+v", posts)
	}
}

func TestHasManyEagerLoadingUsesOrdinalForNumericTextKeys(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE numeric_users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE numeric_posts (id INTEGER PRIMARY KEY, relation_numeric_user_id TEXT)",
		"INSERT INTO numeric_users (id) VALUES (2)",
		"INSERT INTO numeric_posts (id, relation_numeric_user_id) VALUES (1, '2')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []relationNumericUser
	if err := q.Model(&relationNumericUser{}).With("Posts").Find(&users); err != nil {
		t.Fatalf("numeric-text eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Posts[0].ID != 1 {
		t.Fatalf("numeric text key relation was not attached: %+v", users)
	}
}

func TestNestedEagerLoadingAllocatesEmbeddedPointerRelations(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER)",
		"CREATE TABLE comments (id INTEGER PRIMARY KEY, post_id INTEGER, body TEXT)",
		"INSERT INTO users (id) VALUES (1)",
		"INSERT INTO posts (id, user_id) VALUES (1, 1)",
		"INSERT INTO comments (id, post_id, body) VALUES (1, 1, 'hello')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Comment struct {
		ID     int
		PostID int
		Body   string
	}
	type PostRelations struct {
		Comments []Comment
	}
	type Post struct {
		ID     int
		UserID int
		*PostRelations
	}
	type User struct {
		ID    int
		Posts []Post
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	if err := q.Model(&User{}).With("Posts.Comments").Find(&users); err != nil {
		t.Fatalf("embedded-pointer nested eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Posts) != 1 || users[0].Posts[0].PostRelations == nil || len(users[0].Posts[0].Comments) != 1 {
		t.Fatalf("embedded-pointer nested relation was not loaded: %+v", users)
	}
}

func TestWithCountAndExistsUseTableNameAndSoftDeletes(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE relation_custom_users (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE custom_relation_posts (id INTEGER PRIMARY KEY, relation_custom_user_id INTEGER, deleted_at DATETIME)",
		"INSERT INTO relation_custom_users (id, name) VALUES (1, 'u1'), (2, 'u2')",
		"INSERT INTO custom_relation_posts (id, relation_custom_user_id, deleted_at) VALUES (1, 1, NULL), (2, 1, '2024-01-01 00:00:00')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	q.EnableQueryLog()
	var users []relationCustomUser
	err = q.Model(&relationCustomUser{}).WithCount("Posts").WithExists("Posts").Find(&users)
	if err != nil {
		t.Fatalf("WithCount/WithExists failed: %v", err)
	}
	if len(users) != 2 || users[0].PostsCount != 1 || !users[0].PostsExists || users[1].PostsCount != 0 || users[1].PostsExists {
		t.Fatalf("count/exists did not exclude soft-deleted rows: %+v", users)
	}
	logs := q.GetQueryLog()
	if len(logs) == 0 || !strings.Contains(logs[0].Query, "custom_relation_posts") || !strings.Contains(logs[0].Query, "deleted_at IS NULL") {
		t.Fatalf("count/exists subqueries did not use the custom table and soft-delete filter: %#v", logs)
	}
}

func TestWithCountAndExistsCorrelateSelfRelations(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE employees (id INTEGER PRIMARY KEY, relation_employee_id INTEGER)",
		"INSERT INTO employees (id, relation_employee_id) VALUES (1, NULL), (2, 1), (3, 1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var employees []relationEmployee
	if err := q.Model(&relationEmployee{}).WithCount("Reports").WithExists("Reports").Find(&employees); err != nil {
		t.Fatalf("self-relation count/exists failed: %v", err)
	}
	counts := make(map[int]int)
	exists := make(map[int]bool)
	for _, employee := range employees {
		counts[employee.ID] = employee.ReportsCount
		exists[employee.ID] = employee.ReportsExists
	}
	if counts[1] != 2 || !exists[1] || counts[2] != 0 || exists[2] || counts[3] != 0 || exists[3] {
		t.Fatalf("self-relation count/exists was not correlated to the outer row: %+v", employees)
	}

	var constrainedEmployees []relationEmployee
	constraint := func(q orm.Query) orm.Query {
		return q.Where("employees.id", 2)
	}
	err = q.Model(&relationEmployee{}).WithCount("Reports", constraint).WithExists("Reports", constraint).Find(&constrainedEmployees)
	if err != nil {
		t.Fatalf("table-qualified self-relation constraint failed: %v", err)
	}
	for _, employee := range constrainedEmployees {
		if employee.ID == 1 && employee.ReportsCount != 1 {
			t.Fatalf("table-qualified self-relation constraint was not applied to the inner alias: %+v", constrainedEmployees)
		}
	}
}

func TestWithCountBinaryConstraintStaysOneBinding(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER, digest BLOB)",
		"INSERT INTO users (id) VALUES (1)",
		"INSERT INTO posts (id, user_id, digest) VALUES (1, 1, x'0102'), (2, 1, x'0103')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}

	type Post struct {
		ID     int
		UserID int
		Digest []byte
	}
	type User struct {
		ID         int
		Posts      []Post `db:"-"`
		PostsCount int
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	err = q.Model(&User{}).WithCount("Posts", func(q orm.Query) orm.Query {
		return q.Where("digest = ?", []byte{1, 2})
	}).Find(&users)
	if err != nil {
		t.Fatalf("binary-constrained WithCount failed: %v", err)
	}
	if len(users) != 1 || users[0].PostsCount != 1 {
		t.Fatalf("binary constraint was not bound as one scalar: %+v", users)
	}
}

func TestManyToManyLimitSpansLargeRelatedKeySet(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE roles (id INTEGER PRIMARY KEY, name TEXT)",
		"CREATE TABLE user_roles (user_id INTEGER, role_id INTEGER)",
		"INSERT INTO users (id) VALUES (1)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("Failed to begin setup transaction: %v", err)
	}
	for i := 1; i <= 501; i++ {
		if _, err := tx.Exec("INSERT INTO roles (id, name) VALUES (?, ?)", i, "role"); err != nil {
			_ = tx.Rollback()
			t.Fatalf("Failed to insert role: %v", err)
		}
		if _, err := tx.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (1, ?)", i); err != nil {
			_ = tx.Rollback()
			t.Fatalf("Failed to insert pivot row: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Failed to commit setup transaction: %v", err)
	}

	type Role struct {
		ID   int
		Name string
	}
	type User struct {
		ID    int
		Roles []Role `neat:"many_to_many:user_roles"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var users []User
	err = q.Model(&User{}).With("Roles", func(q orm.Query) orm.Query {
		return q.Order("id DESC").Limit(1)
	}).Find(&users)
	if err != nil {
		t.Fatalf("limited many-to-many eager loading failed: %v", err)
	}
	if len(users) != 1 || len(users[0].Roles) != 1 || users[0].Roles[0].ID != 501 {
		t.Fatalf("limit/order was not applied once across the full related key set: %+v", users)
	}
}

func TestManyToManyEagerLoadingDeduplicatesEquivalentKeysAcrossBatches(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()

	statements := []string{
		"CREATE TABLE accounts (code TEXT COLLATE NOCASE PRIMARY KEY)",
		"CREATE TABLE roles (code TEXT COLLATE NOCASE PRIMARY KEY, name TEXT)",
		"CREATE TABLE account_roles (account_code TEXT COLLATE NOCASE NOT NULL, role_code TEXT COLLATE NOCASE NOT NULL)",
		"INSERT INTO accounts (code) VALUES ('acme')",
		"INSERT INTO roles (code, name) VALUES ('editor', 'Editor')",
		"INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', 'Editor')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("Failed test setup: %v", err)
		}
	}
	for i := 0; i < 499; i++ {
		if _, err := db.Exec("INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', ?)", fmt.Sprintf("filler-%03d", i)); err != nil {
			t.Fatalf("Failed filler setup: %v", err)
		}
	}
	if _, err := db.Exec("INSERT INTO account_roles (account_code, role_code) VALUES ('Acme', 'editor')"); err != nil {
		t.Fatalf("Failed duplicate-key setup: %v", err)
	}

	type Role struct {
		Code string `db:"code"`
		Name string `db:"name"`
	}
	type Account struct {
		Code  string `db:"code"`
		Roles []Role `db:"-" neat:"many_to_many:account_roles;foreignPivotKey:account_code;relatedPivotKey:role_code;localKey:code;relatedKey:code"`
	}
	q := NewQuery(context.Background(), db, nil, "", nil, nil)
	var accounts []Account
	if err := q.Model(&Account{}).With("Roles").Find(&accounts); err != nil {
		t.Fatalf("cross-batch many-to-many eager loading failed: %v", err)
	}
	if len(accounts) != 1 || len(accounts[0].Roles) != 1 {
		t.Fatalf("expected one deduplicated role across key batches, got %+v", accounts)
	}
}
