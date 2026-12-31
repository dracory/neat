package assert

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestVerifySnapshotMissingMismatchAndUpdate(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "example.snap.json")

	t.Setenv(UpdateSnapshotsEnv, "false")
	if err := verifySnapshot(path, []byte("first\n")); !errors.Is(err, errSnapshotMissing) {
		t.Fatalf("expected missing snapshot error, got %v", err)
	}

	if err := os.WriteFile(path, []byte("first\n"), 0o644); err != nil {
		t.Fatalf("failed to write fixture: %v", err)
	}
	if err := verifySnapshot(path, []byte("second\n")); !errors.Is(err, errSnapshotMismatch) {
		t.Fatalf("expected mismatch error, got %v", err)
	}

	t.Setenv(UpdateSnapshotsEnv, "true")
	if err := verifySnapshot(path, []byte("second\n")); err != nil {
		t.Fatalf("expected update to succeed, got %v", err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read updated snapshot: %v", err)
	}
	if string(contents) != "second\n" {
		t.Fatalf("expected updated contents %q, got %q", "second\n", string(contents))
	}

	t.Setenv(UpdateSnapshotsEnv, "false")
	if err := verifySnapshot(path, []byte("second\n")); err != nil {
		t.Fatalf("expected updated snapshot to match, got %v", err)
	}
}

func TestSanitizeSnapshotName(t *testing.T) {
	tests := map[string]string{
		"TestExample/subtest":      "TestExample_subtest",
		"spaces and/punctuation!":  "spaces_and_punctuation",
		"already-valid_name-123":   "already-valid_name-123",
		"///":                      "snapshot",
		"leading---valid___ending": "leading---valid___ending",
	}

	for input, expected := range tests {
		if actual := sanitizeSnapshotName(input); actual != expected {
			t.Errorf("expected %q to sanitize to %q, got %q", input, expected, actual)
		}
	}
}

func TestSnapshotPathUsesTestAndSnapshotNames(t *testing.T) {
	path := snapshotPath(t, snapshotConfig{
		directory: "testdata/snapshots",
		name:      "user rows",
	})
	expectedPrefix := filepath.Join("testdata", "snapshots", "TestSnapshotPathUsesTestAndSnapshotNames_user_rows_")
	if !strings.HasPrefix(path, expectedPrefix) || !strings.HasSuffix(path, ".snap.json") {
		t.Fatalf("unexpected snapshot path %q", path)
	}
}

func TestSnapshotPathIsCollisionResistant(t *testing.T) {
	directory := t.TempDir()
	paths := map[string]string{
		"punctuation":        snapshotPathForNames("TestUsers/case.v1", "", directory),
		"underscore":         snapshotPathForNames("TestUsers/case_v1", "", directory),
		"joined-test-name":   snapshotPathForNames("TestUsers_case", "v1", directory),
		"joined-suffix-name": snapshotPathForNames("TestUsers", "case_v1", directory),
	}

	seen := make(map[string]string, len(paths))
	for label, path := range paths {
		if previous, exists := seen[path]; exists {
			t.Fatalf("%s and %s share snapshot path %q", previous, label, path)
		}
		seen[path] = label
	}
}

func TestSnapshotPathCapsLongNamesAtFilenameLimit(t *testing.T) {
	tests := map[string]string{
		"ascii":     strings.Repeat("a", 300),
		"multibyte": strings.Repeat("", 100),
	}

	for label, testName := range tests {
		path := snapshotPathForNames(testName, "snapshot", t.TempDir())
		filename := filepath.Base(path)
		if len(filename) > 255 {
			t.Errorf("%s filename is %d bytes: %q", label, len(filename), filename)
		}
		if !utf8.ValidString(filename) {
			t.Errorf("%s filename is invalid UTF-8: %q", label, filename)
		}
	}

	first := snapshotPathForNames(strings.Repeat("a", 300)+"first", "", t.TempDir())
	second := snapshotPathForNames(strings.Repeat("a", 300)+"second", "", t.TempDir())
	if filepath.Base(first) == filepath.Base(second) {
		t.Error("truncated snapshot paths should remain distinct through their identity hash")
	}
}
