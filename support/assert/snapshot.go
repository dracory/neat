// Package assert provides test assertions for neat.
package assert

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// UpdateSnapshotsEnv is the environment variable that enables snapshot updates.
// Set it to 1, true, or yes to create or refresh snapshots.
const UpdateSnapshotsEnv = "UPDATE_SNAPSHOTS"

// defaultSnapshotDirectory is the conventional location for checked-in snapshots.
const defaultSnapshotDirectory = "testdata/snapshots"

var (
	// errSnapshotMissing reports that no stored snapshot exists.
	errSnapshotMissing = errors.New("snapshot missing")
	// errSnapshotMismatch reports that current output differs from the stored snapshot.
	errSnapshotMismatch = errors.New("snapshot mismatch")
)

// snapshotConfig contains the resolved options for one snapshot assertion.
type snapshotConfig struct {
	directory string
	name      string
}

// SnapshotOption configures a snapshot assertion.
type SnapshotOption func(*snapshotConfig)

// WithSnapshotDirectory stores the snapshot in directory instead of testdata/snapshots.
func WithSnapshotDirectory(directory string) SnapshotOption {
	return func(config *snapshotConfig) {
		config.directory = directory
	}
}

// WithSnapshotName adds a stable suffix to the snapshot file name.
func WithSnapshotName(name string) SnapshotOption {
	return func(config *snapshotConfig) {
		config.name = name
	}
}

// newSnapshotConfig resolves assertion options over the default configuration.
func newSnapshotConfig(options []SnapshotOption) snapshotConfig {
	config := snapshotConfig{directory: defaultSnapshotDirectory}
	for _, option := range options {
		option(&config)
	}
	return config
}

// assertSnapshot serializes payload deterministically and compares it with its file.
func assertSnapshot(tb testing.TB, payload any, options []SnapshotOption) {
	tb.Helper()

	actual, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		tb.Fatalf("failed to encode snapshot: %v", err)
	}
	actual = append(actual, '\n')

	config := newSnapshotConfig(options)
	path := snapshotPath(tb, config)
	if err := verifySnapshot(path, actual); err != nil {
		tb.Errorf("%v", err)
	}
}

// verifySnapshot updates or verifies one snapshot depending on UPDATE_SNAPSHOTS.
func verifySnapshot(path string, actual []byte) error {
	if snapshotsUpdateEnabled() {
		if err := writeSnapshot(path, actual); err != nil {
			return fmt.Errorf("failed to update snapshot %s: %w", path, err)
		}
		return nil
	}

	expected, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w %s; create it with %s=true go test", errSnapshotMissing, path, UpdateSnapshotsEnv)
		}
		return fmt.Errorf("failed to read snapshot %s: %w", path, err)
	}
	if !bytes.Equal(expected, actual) {
		return fmt.Errorf("%w %s; update it with %s=true go test", errSnapshotMismatch, path, UpdateSnapshotsEnv)
	}
	return nil
}

// snapshotPath returns the snapshot path for the current test.
func snapshotPath(tb testing.TB, config snapshotConfig) string {
	return snapshotPathForNames(tb.Name(), config.name, config.directory)
}

// snapshotPathForNames returns a readable collision-resistant path bounded by filename limits.
func snapshotPathForNames(testName, snapshotName, directory string) string {
	displayName := sanitizeSnapshotName(testName)
	if snapshotName != "" {
		displayName += "_" + sanitizeSnapshotName(snapshotName)
	}

	identity := strconv.Quote(testName) + strconv.Quote(snapshotName)
	sum := sha256.Sum256([]byte(identity))
	hash := fmt.Sprintf("%x", sum)[:12]
	displayName = truncateSnapshotDisplayName(displayName, 232)
	return filepath.Join(directory, displayName+"_"+hash+".snap.json")
}

// truncateSnapshotDisplayName truncates a readable name without splitting UTF-8 characters.
func truncateSnapshotDisplayName(name string, maxBytes int) string {
	if len(name) <= maxBytes {
		return name
	}

	end := 0
	for index, r := range name {
		width := utf8.RuneLen(r)
		if index+width > maxBytes {
			break
		}
		end = index + width
	}
	return name[:end]
}

// sanitizeSnapshotName converts arbitrary test text into filename-safe readable text.
func sanitizeSnapshotName(name string) string {
	var result strings.Builder
	lastUnderscore := false
	for _, r := range name {
		valid := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
		if valid {
			result.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			result.WriteByte('_')
			lastUnderscore = true
		}
	}
	sanitized := strings.Trim(result.String(), "_")
	if sanitized == "" {
		return "snapshot"
	}
	return sanitized
}

// snapshotsUpdateEnabled reports whether snapshot files may be created or refreshed.
func snapshotsUpdateEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(UpdateSnapshotsEnv))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

// writeSnapshot atomically writes snapshot contents with conventional file permissions.
func writeSnapshot(path string, contents []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	file, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*")
	if err != nil {
		return err
	}
	temporaryPath := file.Name()
	defer func() { _ = os.Remove(temporaryPath) }()

	if _, err := file.Write(contents); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Chmod(0o644); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
