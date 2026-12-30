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
	InvalidateTags(ctx context.Context, tags ...string) error
}
