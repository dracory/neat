package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

type queryErrorCaptureLogger struct {
	mu       sync.Mutex
	errors   []string
	warnings []string
}

func (l *queryErrorCaptureLogger) Debugf(format string, args ...any) {}
func (l *queryErrorCaptureLogger) Infof(format string, args ...any)  {}
func (l *queryErrorCaptureLogger) Warning(args ...any)               {}
func (l *queryErrorCaptureLogger) Warningf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}
func (l *queryErrorCaptureLogger) Errorf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}
func (l *queryErrorCaptureLogger) errorMessages() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string{}, l.errors...)
}

func openErrorContextTestQuery(t *testing.T, logger *queryErrorCaptureLogger) *Query {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return NewQuery(context.Background(), sqlDB, nil, "default", nil, logger)
}

func TestNormalizeQueryShapeRemovesLiteralsAndComments(t *testing.T) {
	shape := normalizeQueryShape("SELECT * FROM users WHERE name = 'John''s' AND age = 42 AND id = $1 -- hidden comment\nAND note = $$secret$$")

	for _, forbidden := range []string{"John", "42", "hidden comment", "secret"} {
		if strings.Contains(shape, forbidden) {
			t.Errorf("normalized query shape contains %q: %s", forbidden, shape)
		}
	}
	if !strings.Contains(shape, "$1") {
		t.Errorf("normalized query shape should preserve positional placeholders, got: %s", shape)
	}
	placeholderShape := normalizeQueryShape("SELECT * FROM users WHERE id = ?1 AND other = :2")
	if !strings.Contains(placeholderShape, "?1") || !strings.Contains(placeholderShape, ":2") {
		t.Errorf("normalized query shape should preserve numbered placeholders, got: %s", placeholderShape)
	}
	if strings.Contains(shape, "\n") || strings.Contains(shape, "  ") {
		t.Errorf("normalized query shape should be compact, got: %q", shape)
	}

	numericShape := normalizeQueryShape("SELECT 0xFF, 1e10, -42.5")
	for _, forbidden := range []string{"FF", "e10", "42"} {
		if strings.Contains(numericShape, forbidden) {
			t.Errorf("normalized query shape contains numeric literal %q: %s", forbidden, numericShape)
		}
	}

	hashCommentShape := normalizeQueryShape("SELECT * FROM users # hidden comment\nWHERE id = 7")
	if strings.Contains(hashCommentShape, "hidden comment") {
		t.Errorf("normalized query shape should remove hash comments, got: %s", hashCommentShape)
	}

	identifierShape := normalizeQueryShape("SELECT \"name\" FROM \"users\" WHERE \"age\" = 42")
	if !strings.Contains(identifierShape, "\"users\"") || !strings.Contains(identifierShape, "\"age\"") {
		t.Errorf("normalized query shape should preserve quoted identifiers, got: %s", identifierShape)
	}
	if strings.Contains(identifierShape, "42") {
		t.Errorf("normalized query shape should still remove numeric literals, got: %s", identifierShape)
	}
}

func TestFailQueryRecordsFailedQueryTiming(t *testing.T) {
	q := NewQuery(context.Background(), nil, nil, "default", nil, nil)
	q.EnableQueryLog()

	err := q.failQuery(
		"SELECT * FROM missing_table WHERE name = ?",
		[]any{"secret"},
		time.Now().Add(-25*time.Millisecond),
		fmt.Errorf("failed to execute query: %w", errors.New("SQL syntax error")),
	)
	if err == nil {
		t.Fatal("expected error")
	}

	logs := q.GetQueryLog()
	if len(logs) != 1 {
		t.Fatalf("expected failed query to be logged once, got %d entries", len(logs))
	}
	if logs[0].Time < 25 {
		t.Errorf("expected failed query duration to be tracked, got %.1fms", logs[0].Time)
	}
	if len(logs[0].Bindings) != 0 {
		t.Errorf("expected production query log bindings to remain redacted, got %d", len(logs[0].Bindings))
	}
}

func TestDebugFailedQueryErrorContainsShapeDurationAndStackTrace(t *testing.T) {
	logger := &queryErrorCaptureLogger{}
	q := openErrorContextTestQuery(t, logger)
	q.EnableDebug()
	q.EnableQueryLog()

	raw := "SELECT * FROM missing_table WHERE name = 'secret' AND age = 42"
	query := q.Raw(raw).(*Query)
	var dest map[string]any
	err := query.First(&dest)
	if err == nil {
		t.Fatal("expected query error")
	}

	errText := err.Error()
	for _, expected := range []string{"query shape:", "duration:", "stack trace:", ".go:"} {
		if !strings.Contains(errText, expected) {
			t.Errorf("debug error should contain %q, got:\n%s", expected, errText)
		}
	}
	if strings.Contains(errText, "secret") {
		t.Errorf("debug error leaked inline literal through normalized query shape:\n%s", errText)
	}

	var shaped interface{ QueryShape() string }
	if !errors.As(err, &shaped) {
		t.Fatal("expected error to expose a query shape")
	}
	if shape := shaped.QueryShape(); shape != "SELECT * FROM missing_table WHERE name = ? AND age = ?" {
		t.Errorf("unexpected query shape: %s", shape)
	}

	logMessages := logger.errorMessages()
	if len(logMessages) != 1 {
		t.Fatalf("expected exactly one failed-query log entry, got %d: %v", len(logMessages), logMessages)
	}
	logMessage := logMessages[0]
	if !strings.Contains(logMessage, "[failed query") || !strings.Contains(logMessage, "ms]") {
		t.Errorf("failed-query log should contain duration, got: %s", logMessage)
	}
	if !strings.Contains(logMessage, "SELECT * FROM missing_table WHERE name = ? AND age = ?") {
		t.Errorf("failed-query log should contain normalized query shape, got: %s", logMessage)
	}
	if strings.Contains(logMessage, "secret") {
		t.Errorf("failed-query log leaked inline literal: %s", logMessage)
	}
}

func TestProductionFailedQueryErrorDoesNotContainDebugContext(t *testing.T) {
	logger := &queryErrorCaptureLogger{}
	q := openErrorContextTestQuery(t, logger)
	q.EnableQueryLog()

	raw := "SELECT * FROM missing_table WHERE name = 'secret'"
	query := q.Raw(raw).(*Query)
	var dest map[string]any
	err := query.First(&dest)
	if err == nil {
		t.Fatal("expected query error")
	}

	if err.Error() != "database operation failed" {
		t.Errorf("expected production error to be redacted, got: %s", err.Error())
	}
	for _, forbidden := range []string{"secret", "stack trace", "duration:", "query shape:"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Errorf("production error contains debug detail %q: %s", forbidden, err.Error())
		}
	}
	if len(logger.errorMessages()) != 0 {
		t.Errorf("expected no debug failure logs in production mode, got: %v", logger.errorMessages())
	}
	if len(q.GetQueryLog()) != 1 {
		t.Errorf("expected failed query to be captured in query log, got %d entries", len(q.GetQueryLog()))
	}
}

func TestFailQueryPreservesContextCancellation(t *testing.T) {
	q := NewQuery(context.Background(), nil, nil, "default", nil, nil)
	err := q.failQuery(
		"SELECT * FROM users",
		nil,
		time.Now(),
		fmt.Errorf("failed to execute query: %w", context.Canceled),
	)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context cancellation to remain matchable, got: %v", err)
	}
	if err.Error() == "database operation failed" {
		t.Errorf("context cancellation must not be redacted")
	}
}
