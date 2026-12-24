package query

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strconv"
	"testing"

	"github.com/dracory/neat/contracts/database/orm"
	dbdriver "github.com/dracory/neat/database/driver"
	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	_ "modernc.org/sqlite"
)

type propertyPredicate struct {
	column   int
	operator string
	value    int
}

func (p propertyPredicate) sql() string {
	return fmt.Sprintf("c%d %s ?", p.column, p.operator)
}

func makePropertyPredicates(values, operatorIndexes []int) []propertyPredicate {
	operators := []string{"=", ">", "<"}
	predicates := make([]propertyPredicate, len(values))
	for i, value := range values {
		predicates[i] = propertyPredicate{
			column:   i % 3,
			operator: operators[operatorIndexes[i]%len(operators)],
			value:    value,
		}
	}
	return predicates
}

func deterministicPermutation(length, seed int) []int {
	indices := make([]int, length)
	for i := range indices {
		indices[i] = i
	}
	rand.New(rand.NewSource(int64(seed))).Shuffle(length, func(i, j int) {
		indices[i], indices[j] = indices[j], indices[i]
	})
	return indices
}

func newPropertyQuery() *Query {
	q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "sqlite"}, "", nil, nil)
	q.Table("property_rows")
	q.Select("id")
	return q
}

func openPropertyDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func resetPropertyRows(db *sql.DB, flatRows []int) error {
	if _, err := db.Exec("DROP TABLE IF EXISTS property_rows"); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE TABLE property_rows (id INTEGER PRIMARY KEY, c0 INTEGER NOT NULL, c1 INTEGER NOT NULL, c2 INTEGER NOT NULL)"); err != nil {
		return err
	}
	for row := 0; row < len(flatRows)/3; row++ {
		if _, err := db.Exec(
			"INSERT INTO property_rows (id, c0, c1, c2) VALUES (?, ?, ?, ?)",
			row+1,
			flatRows[row*3],
			flatRows[row*3+1],
			flatRows[row*3+2],
		); err != nil {
			return err
		}
	}
	return nil
}

func queryPropertyIDs(db *sql.DB, sqlText string, args []any) ([]int, error) {
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func TestPropertyOrthogonalBuilderCallsCommute(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	properties := gopter.NewProperties(parameters)

	properties.Property("orthogonal fluent calls produce identical SQL regardless of call order", prop.ForAll(
		func(seed int, dialectIndex int) (string, error) {
			dialects := []string{"sqlite", "mysql", "postgres"}
			dialect := dialects[dialectIndex%len(dialects)]
			operations := deterministicPermutation(9, seed)

			build := func(order []int) (string, []any, error) {
				q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: dialect}, "", nil, nil)
				for _, operation := range order {
					switch operation {
					case 0:
						q.Table("users")
					case 1:
						q.Select([]string{"id", "name"})
					case 2:
						q.Join("profiles ON profiles.user_id = users.id")
					case 3:
						q.Where("age > ?", 18)
					case 4:
						q.Group("name")
					case 5:
						q.Having("COUNT(id) > ?", 1)
					case 6:
						q.OrderBy("name", "desc")
					case 7:
						q.Limit(10)
					case 8:
						q.Offset(5)
					}
				}
				if q.buildError != nil {
					return "", nil, q.buildError
				}
				sqlText, args := NewBuilder(q).BuildSelect()
				return sqlText, args, nil
			}

			canonicalOrder := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
			wantSQL, wantArgs, err := build(canonicalOrder)
			if err != nil {
				return "", err
			}
			gotSQL, gotArgs, err := build(operations)
			if err != nil {
				return "", err
			}
			if gotSQL != wantSQL || !reflect.DeepEqual(gotArgs, wantArgs) {
				return fmt.Sprintf("order %v differs\nwant: %s %#v\ngot:  %s %#v", operations, wantSQL, wantArgs, gotSQL, gotArgs), nil
			}
			return "", nil
		},
		gen.Int(),
		gen.IntRange(0, 2),
	))

	properties.TestingRun(t)
}

func TestPropertyWhereCommutativity(t *testing.T) {
	db := openPropertyDB(t)
	parameters := gopter.DefaultTestParameters()
	properties := gopter.NewProperties(parameters)

	properties.Property("AND where predicates are semantically commutative", prop.ForAll(
		func(flatRows, values, operatorIndexes []int, seed int) (string, error) {
			if err := resetPropertyRows(db, flatRows); err != nil {
				return "", err
			}
			predicates := makePropertyPredicates(values, operatorIndexes)
			permutation := deterministicPermutation(len(predicates), seed)

			build := func(order []int) (string, []any) {
				q := newPropertyQuery()
				for _, index := range order {
					predicate := predicates[index]
					q.Where(predicate.sql(), predicate.value)
				}
				return NewBuilder(q).BuildSelect()
			}

			originalOrder := []int{0, 1, 2}
			firstSQL, firstArgs := build(originalOrder)
			secondSQL, secondArgs := build(permutation)
			firstIDs, err := queryPropertyIDs(db, firstSQL, firstArgs)
			if err != nil {
				return "", fmt.Errorf("original query %q: %w", firstSQL, err)
			}
			secondIDs, err := queryPropertyIDs(db, secondSQL, secondArgs)
			if err != nil {
				return "", fmt.Errorf("permuted query %q: %w", secondSQL, err)
			}
			if !reflect.DeepEqual(firstIDs, secondIDs) {
				return fmt.Sprintf("ids differ: original %v from %s, permuted %v from %s", firstIDs, firstSQL, secondIDs, secondSQL), nil
			}
			return "", nil
		},
		gen.SliceOfN(18, gen.IntRange(0, 6)),
		gen.SliceOfN(3, gen.IntRange(-1, 7)),
		gen.SliceOfN(3, gen.IntRange(0, 2)),
		gen.Int(),
	))

	properties.TestingRun(t)
}

func TestPropertyWhereAssociativity(t *testing.T) {
	db := openPropertyDB(t)
	parameters := gopter.DefaultTestParameters()
	properties := gopter.NewProperties(parameters)

	properties.Property("where predicates are semantically associative for a single boolean operator", prop.ForAll(
		func(flatRows, values, operatorIndexes []int, connectorIndex int) (string, error) {
			if err := resetPropertyRows(db, flatRows); err != nil {
				return "", err
			}
			predicates := makePropertyPredicates(values, operatorIndexes)
			connector := "AND"
			if connectorIndex%2 == 1 {
				connector = "OR"
			}

			left := predicates[0].sql()
			for i := 1; i < len(predicates); i++ {
				left = "(" + left + " " + connector + " " + predicates[i].sql() + ")"
			}
			right := predicates[len(predicates)-1].sql()
			for i := len(predicates) - 2; i >= 0; i-- {
				right = "(" + predicates[i].sql() + " " + connector + " " + right + ")"
			}

			args := make([]any, len(predicates))
			for i, predicate := range predicates {
				args[i] = predicate.value
			}
			build := func(expression string) (string, []any) {
				q := newPropertyQuery()
				q.Where(expression, args...)
				return NewBuilder(q).BuildSelect()
			}

			leftSQL, leftArgs := build(left)
			rightSQL, rightArgs := build(right)
			leftIDs, err := queryPropertyIDs(db, leftSQL, leftArgs)
			if err != nil {
				return "", fmt.Errorf("left-associated query %q: %w", leftSQL, err)
			}
			rightIDs, err := queryPropertyIDs(db, rightSQL, rightArgs)
			if err != nil {
				return "", fmt.Errorf("right-associated query %q: %w", rightSQL, err)
			}
			if !reflect.DeepEqual(leftIDs, rightIDs) {
				return fmt.Sprintf("ids differ: left %v from %s, right %v from %s", leftIDs, leftSQL, rightIDs, rightSQL), nil
			}
			return "", nil
		},
		gen.SliceOfN(18, gen.IntRange(0, 6)),
		gen.SliceOfN(4, gen.IntRange(-1, 7)),
		gen.SliceOfN(4, gen.IntRange(0, 2)),
		gen.IntRange(0, 1),
	))

	properties.TestingRun(t)
}

func resetJoinPropertyRows(db *sql.DB, usersPresent, profilesPresent, profileScores, ordersPresent, orderTotals []int) error {
	for _, table := range []string{"orders", "profiles", "users"} {
		if _, err := db.Exec("DROP TABLE IF EXISTS " + table); err != nil {
			return err
		}
	}
	statements := []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY)",
		"CREATE TABLE profiles (user_id INTEGER NOT NULL, score INTEGER NOT NULL)",
		"CREATE TABLE orders (user_id INTEGER NOT NULL, total INTEGER NOT NULL)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}

	for userIndex, present := range usersPresent {
		userID := userIndex + 1
		if present == 1 {
			if _, err := db.Exec("INSERT INTO users (id) VALUES (?)", userID); err != nil {
				return err
			}
		}
		for slot := 0; slot < 2; slot++ {
			entryIndex := userIndex*2 + slot
			if profilesPresent[entryIndex] == 1 {
				if _, err := db.Exec("INSERT INTO profiles (user_id, score) VALUES (?, ?)", userID, profileScores[entryIndex]); err != nil {
					return err
				}
			}
			if ordersPresent[entryIndex] == 1 {
				if _, err := db.Exec("INSERT INTO orders (user_id, total) VALUES (?, ?)", userID, orderTotals[entryIndex]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func queryJoinPropertyRows(db *sql.DB, sqlText string, args []any) ([][3]int, error) {
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var result [][3]int
	for rows.Next() {
		var row [3]int
		if err := rows.Scan(&row[0], &row[1], &row[2]); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func TestPropertyInnerJoinOrderIndependence(t *testing.T) {
	db := openPropertyDB(t)
	parameters := gopter.DefaultTestParameters()
	properties := gopter.NewProperties(parameters)

	properties.Property("inner join order does not change result rows", prop.ForAll(
		func(usersPresent, profilesPresent, profileScores, ordersPresent, orderTotals []int) (string, error) {
			if err := resetJoinPropertyRows(db, usersPresent, profilesPresent, profileScores, ordersPresent, orderTotals); err != nil {
				return "", err
			}

			build := func(profilesFirst bool) (string, []any) {
				q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "sqlite"}, "", nil, nil)
				q.Table("users")
				q.Select("users.id, profiles.score, orders.total")
				profilesJoin := "profiles ON profiles.user_id = users.id"
				ordersJoin := "orders ON orders.user_id = users.id"
				if profilesFirst {
					q.Join(profilesJoin)
					q.Join(ordersJoin)
				} else {
					q.Join(ordersJoin)
					q.Join(profilesJoin)
				}
				q.OrderBy("users.id")
				q.OrderBy("profiles.score")
				q.OrderBy("orders.total")
				return NewBuilder(q).BuildSelect()
			}

			firstSQL, firstArgs := build(true)
			secondSQL, secondArgs := build(false)
			firstRows, err := queryJoinPropertyRows(db, firstSQL, firstArgs)
			if err != nil {
				return "", fmt.Errorf("first join order %q: %w", firstSQL, err)
			}
			secondRows, err := queryJoinPropertyRows(db, secondSQL, secondArgs)
			if err != nil {
				return "", fmt.Errorf("second join order %q: %w", secondSQL, err)
			}
			if !reflect.DeepEqual(firstRows, secondRows) {
				return fmt.Sprintf("rows differ: first %v from %s, second %v from %s", firstRows, firstSQL, secondRows, secondSQL), nil
			}
			return "", nil
		},
		gen.SliceOfN(5, gen.IntRange(0, 1)),
		gen.SliceOfN(10, gen.IntRange(0, 1)),
		gen.SliceOfN(10, gen.IntRange(0, 6)),
		gen.SliceOfN(10, gen.IntRange(0, 1)),
		gen.SliceOfN(10, gen.IntRange(0, 6)),
	))

	properties.TestingRun(t)
}

var numberedPlaceholderPatterns = map[string]*regexp.Regexp{
	"postgres":  regexp.MustCompile(`\$(\d+)`),
	"sqlserver": regexp.MustCompile(`@p(\d+)`),
	"oracle":    regexp.MustCompile(`:(\d+)`),
}

func newPropertyDriver(dialect string) dbdriver.Driver {
	switch dialect {
	case "mysql":
		return dbdriver.NewMySQL()
	case "postgres":
		return dbdriver.NewPostgreSQL()
	case "sqlserver":
		return dbdriver.NewSQLServer()
	case "oracle":
		return dbdriver.NewOracle()
	default:
		return dbdriver.NewSQLite()
	}
}

func TestPropertyParameterBindingCorrectness(t *testing.T) {
	parameters := gopter.DefaultTestParameters()
	properties := gopter.NewProperties(parameters)

	properties.Property("compiled SQL has one correctly ordered placeholder per bound argument", prop.ForAll(
		func(values []int, clauseMask int, dialectIndex int) string {
			dialects := []string{"sqlite", "mysql", "postgres", "sqlserver", "oracle"}
			dialect := dialects[dialectIndex%len(dialects)]
			q := NewQuery(context.Background(), nil, newPropertyDriver(dialect), "", nil, nil)
			if clauseMask&64 != 0 {
				q.Table("(SELECT * FROM users WHERE users.score > ?) AS filtered_users", values[8])
			} else {
				q.Table("users")
			}

			if clauseMask&1 != 0 {
				q.Where("c0 = ?", values[0])
			}
			if clauseMask&2 != 0 {
				q.Join("profiles ON profiles.user_id = users.id AND profiles.region = ?", values[1])
			}
			if clauseMask&4 != 0 {
				q.Select("? AS selected_value", values[2])
			}
			if clauseMask&128 != 0 {
				q.Select(func(sub orm.Query) orm.Query {
					return sub.Table("orders").Select("total").Where("total > ?", values[9])
				}, "sq")
			}
			if clauseMask&8 != 0 {
				q.WhereIn("id", []any{values[3], values[4], values[5]})
			}
			if clauseMask&16 != 0 {
				q.OrWhere("c1 < ?", values[6])
			}
			if clauseMask&32 != 0 {
				q.Having("COUNT(id) > ?", values[7])
			}

			if q.buildError != nil {
				return "unexpected build error: " + q.buildError.Error()
			}
			sqlText, args := NewBuilder(q).BuildSelect()

			expectedArgs := make([]any, 0)
			if clauseMask&4 != 0 {
				expectedArgs = append(expectedArgs, values[2])
			}
			if clauseMask&128 != 0 {
				expectedArgs = append(expectedArgs, values[9])
			}
			if clauseMask&64 != 0 {
				expectedArgs = append(expectedArgs, values[8])
			}
			if clauseMask&2 != 0 {
				expectedArgs = append(expectedArgs, values[1])
			}
			if clauseMask&1 != 0 {
				expectedArgs = append(expectedArgs, values[0])
			}
			if clauseMask&8 != 0 {
				expectedArgs = append(expectedArgs, values[3], values[4], values[5])
			}
			if clauseMask&16 != 0 {
				expectedArgs = append(expectedArgs, values[6])
			}
			if clauseMask&32 != 0 {
				expectedArgs = append(expectedArgs, values[7])
			}

			if !reflect.DeepEqual(args, expectedArgs) {
				return fmt.Sprintf("args differ for %s\nwant: %#v\ngot:  %#v\nsql: %s", dialect, expectedArgs, args, sqlText)
			}

			if pattern, numbered := numberedPlaceholderPatterns[dialect]; numbered {
				matches := pattern.FindAllStringSubmatch(sqlText, -1)
				if len(matches) != len(expectedArgs) {
					return fmt.Sprintf("placeholder count differs for %s: got %d want %d in %s", dialect, len(matches), len(expectedArgs), sqlText)
				}
				for i, match := range matches {
					if match[1] != strconv.Itoa(i+1) {
						return fmt.Sprintf("placeholder %d has sequence number %s instead of %d in %s", i+1, match[1], i+1, sqlText)
					}
				}
			} else if countQuestionMarkPlaceholders(sqlText) != len(expectedArgs) {
				return fmt.Sprintf("placeholder count differs for %s: got %d want %d in %s", dialect, countQuestionMarkPlaceholders(sqlText), len(expectedArgs), sqlText)
			}
			return ""
		},
		gen.SliceOfN(10, gen.Int()),
		gen.IntRange(0, 255),
		gen.IntRange(0, 4),
	))

	properties.TestingRun(t)
}

func FuzzWhereSingleValueBinding(f *testing.F) {
	seeds := [][2]string{
		{"name", "ordinary"},
		{"users.name", "'; DROP TABLE users; --"},
		{"age > ?", "1 OR 1=1"},
		{"LENGTH('?') = ?", "x"},
		{"name=? OR 1=1", "x"},
		{"1=1 OR name", "x"},
		{"name = ? UNION SELECT 1", "x"},
		{"name\\", "x"},
		{"A('\xf8') = ?", "0"},
	}
	for _, seed := range seeds {
		f.Add(seed[0], seed[1])
	}

	f.Fuzz(func(t *testing.T, whereQuery string, value string) {
		q := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "sqlite"}, "", nil, nil)
		q.Table("users")
		q.Where(whereQuery, value)
		sqlText, args := NewBuilder(q).BuildSelect()

		accepted := isValidColumnReference(whereQuery) || isSingleValueCondition(whereQuery)
		if !accepted {
			if q.buildError == nil {
				t.Fatalf("unsafe single-value condition %q was accepted in %q", whereQuery, sqlText)
			}
			if len(q.wheres) != 0 {
				t.Fatalf("rejected condition %q was still recorded: %#v", whereQuery, q.wheres)
			}
			return
		}

		if q.buildError != nil {
			t.Fatalf("safe single-value condition %q rejected: %v", whereQuery, q.buildError)
		}
		if len(args) != 1 || args[0] != value {
			t.Fatalf("bound args differ for %q: %#v, want exactly %#v", whereQuery, args, value)
		}
		if countQuestionMarkPlaceholders(sqlText) != 1 {
			t.Fatalf("accepted condition %q compiled with %d placeholders instead of one: %s", whereQuery, countQuestionMarkPlaceholders(sqlText), sqlText)
		}

		buildWithValue := func(probeValue string) string {
			probe := NewQuery(context.Background(), nil, &FakeDriver{DialectName: "sqlite"}, "", nil, nil)
			probe.Table("users")
			probe.Where(whereQuery, probeValue)
			probeSQL, _ := NewBuilder(probe).BuildSelect()
			return probeSQL
		}
		probeSQL := buildWithValue("probe value one")
		if probeSQL != buildWithValue("probe value two") || sqlText != probeSQL {
			t.Fatalf("bound value %q changed compiled SQL: %s", value, sqlText)
		}
	})
}
