package cache

import (
	"context"
	"time"
)

// Backend stores serialized query results.
//
// Implementations must be safe for concurrent use. TTL values less than or
// equal to zero mean the entry does not expire. Tags are opaque grouping keys
// that can be invalidated together.
type Backend interface {
	Get(ctx context.Context, key string) (value []byte, found bool, err error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string) error
	Delete(ctx context.Context, key string) error
	// InvalidateTags removes matching entries and atomically increments each
	// tag's generation, even when no entries currently carry the tag.
	InvalidateTags(ctx context.Context, tags ...string) error
	// Generations returns the current generation for each dependency tag.
	Generations(ctx context.Context, tags ...string) (map[string]uint64, error)
	// SetIfGenerations atomically publishes an entry only when every expected
	// dependency generation is unchanged. This prevents a slow read from
	// republishing a snapshot invalidated by a concurrent write.
	SetIfGenerations(ctx context.Context, key string, value []byte, ttl time.Duration, tags []string, expected map[string]uint64) (published bool, err error)
}
