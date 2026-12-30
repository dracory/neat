package cache

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func setupRedisCacheTest(t *testing.T) (*miniredis.Miniredis, *Redis) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return server, NewRedis(client)
}

func TestRedisSetGetDelete(t *testing.T) {
	_, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "key", []byte("value"), 0, []string{"group"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	value, found, err := backend.Get(ctx, "key")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !found || string(value) != "value" {
		t.Fatalf("unexpected cached value %q found=%v", value, found)
	}
	if err := backend.Delete(ctx, "key"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	_, found, err = backend.Get(ctx, "key")
	if err != nil {
		t.Fatalf("Get after Delete failed: %v", err)
	}
	if found {
		t.Fatal("deleted value was found")
	}
}

func TestRedisTTL(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "key", []byte("value"), time.Minute, nil); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	server.FastForward(time.Minute + time.Second)
	_, found, err := backend.Get(ctx, "key")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if found {
		t.Fatal("expired value was found")
	}
}

func TestRedisInvalidateTags(t *testing.T) {
	_, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "one", []byte("1"), 0, []string{"group"}); err != nil {
		t.Fatalf("Set one failed: %v", err)
	}
	if err := backend.Set(ctx, "two", []byte("2"), 0, []string{"other"}); err != nil {
		t.Fatalf("Set two failed: %v", err)
	}
	if err := backend.InvalidateTags(ctx, "group"); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	if _, found, _ := backend.Get(ctx, "one"); found {
		t.Fatal("tagged value was not invalidated")
	}
	if _, found, _ := backend.Get(ctx, "two"); !found {
		t.Fatal("untagged value was invalidated")
	}
}

func TestRedisOverwriteRetiresOldTags(t *testing.T) {
	_, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "key", []byte("old"), 0, []string{"old-tag"}); err != nil {
		t.Fatalf("Set old failed: %v", err)
	}
	if err := backend.Set(ctx, "key", []byte("new"), 0, []string{"new-tag"}); err != nil {
		t.Fatalf("Set new failed: %v", err)
	}
	if err := backend.InvalidateTags(ctx, "old-tag"); err != nil {
		t.Fatalf("InvalidateTags old failed: %v", err)
	}
	value, found, err := backend.Get(ctx, "key")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !found || string(value) != "new" {
		t.Fatalf("old tag invalidated overwritten value %q found=%v", value, found)
	}
	if err := backend.InvalidateTags(ctx, "new-tag"); err != nil {
		t.Fatalf("InvalidateTags new failed: %v", err)
	}
	if _, found, _ := backend.Get(ctx, "key"); found {
		t.Fatal("new tag did not invalidate value")
	}
}
