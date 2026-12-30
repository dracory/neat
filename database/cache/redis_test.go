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

func TestRedisConditionalPublication(t *testing.T) {
	_, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	generations, err := backend.Generations(ctx, GlobalGenerationTag, "table")
	if err != nil {
		t.Fatalf("Generations failed: %v", err)
	}
	if err := backend.InvalidateTags(ctx, "table"); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	published, err := backend.SetIfGenerations(ctx, "key", []byte("value"), 0, []string{"table"}, generations)
	if err != nil {
		t.Fatalf("SetIfGenerations failed: %v", err)
	}
	if published {
		t.Fatal("stale generation was published")
	}

	generations, _ = backend.Generations(ctx, GlobalGenerationTag, "table")
	published, err = backend.SetIfGenerations(ctx, "key", []byte("value"), 0, []string{"table"}, generations)
	if err != nil {
		t.Fatalf("fresh SetIfGenerations failed: %v", err)
	}
	if !published {
		t.Fatal("fresh generation was not published")
	}
}

func TestRedisExpiredTagDoesNotDeleteReusedKey(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "key", []byte("old"), time.Minute, []string{"old-tag"}); err != nil {
		t.Fatalf("Set old failed: %v", err)
	}
	server.FastForward(2 * time.Minute)
	if err := backend.Set(ctx, "key", []byte("new"), 0, []string{"new-tag"}); err != nil {
		t.Fatalf("Set new failed: %v", err)
	}
	if err := backend.InvalidateTags(ctx, "old-tag"); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	value, found, err := backend.Get(ctx, "key")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !found || string(value) != "new" {
		t.Fatalf("stale tag deleted reused key %q found=%v", value, found)
	}
}

func TestRedisSetPrunesExpiredTagMembers(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()

	if err := backend.Set(ctx, "expired", []byte("old"), time.Minute, []string{"group"}); err != nil {
		t.Fatalf("Set expired failed: %v", err)
	}
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	if err := client.ZAdd(ctx, backend.tagKey("group"), redis.Z{Score: 1, Member: backend.entryKey("expired")}).Err(); err != nil {
		t.Fatalf("ZAdd expired score failed: %v", err)
	}
	if err := backend.Set(ctx, "live", []byte("new"), 0, []string{"group"}); err != nil {
		t.Fatalf("Set live failed: %v", err)
	}

	members, err := client.ZRange(ctx, backend.tagKey("group"), 0, -1).Result()
	if err != nil {
		t.Fatalf("ZRange failed: %v", err)
	}
	if len(members) != 1 || members[0] != backend.entryKey("live") {
		t.Fatalf("expired tag members were not pruned: %v", members)
	}
}

func TestRedisInvalidateUnregistersEmptyTag(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()

	if err := backend.Set(ctx, "key", []byte("value"), 0, []string{"group"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	tagKey := backend.tagKey("group")
	registered, err := client.SIsMember(ctx, backend.registryKey(), tagKey).Result()
	if err != nil || !registered {
		t.Fatalf("tag was not registered: %v %v", registered, err)
	}
	if err := backend.InvalidateTags(ctx, "group"); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	registered, err = client.SIsMember(ctx, backend.registryKey(), tagKey).Result()
	if err != nil {
		t.Fatalf("SIsMember failed: %v", err)
	}
	if registered {
		t.Fatal("empty tag remained registered after invalidation")
	}
}

func TestRedisDeleteUnregistersEmptyTag(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()

	if err := backend.Set(ctx, "key", []byte("value"), 0, []string{"group"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := backend.Delete(ctx, "key"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	registered, err := client.SIsMember(ctx, backend.registryKey(), backend.tagKey("group")).Result()
	if err != nil {
		t.Fatalf("SIsMember failed: %v", err)
	}
	if registered {
		t.Fatal("empty tag remained registered after delete")
	}
}

func TestRedisPruneUnregistersEmptyTag(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()

	if err := backend.Set(ctx, "key", []byte("value"), time.Minute, []string{"group"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	tagKey := backend.tagKey("group")
	if err := client.ZAdd(ctx, tagKey, redis.Z{Score: 1, Member: backend.entryKey("key")}).Err(); err != nil {
		t.Fatalf("ZAdd expired score failed: %v", err)
	}
	if err := redisPruneTagScript.Run(ctx, client, []string{tagKey, backend.registryKey()}, "2").Err(); err != nil {
		t.Fatalf("prune script failed: %v", err)
	}
	registered, err := client.SIsMember(ctx, backend.registryKey(), tagKey).Result()
	if err != nil {
		t.Fatalf("SIsMember failed: %v", err)
	}
	if registered {
		t.Fatal("empty tag remained registered after pruning")
	}
}

func TestRedisPeriodicPruneUsesPipeline(t *testing.T) {
	server, backend := setupRedisCacheTest(t)
	ctx := context.Background()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()

	if err := backend.Set(ctx, "key", []byte("value"), time.Minute, []string{"group"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	tagKey := backend.tagKey("group")
	if err := client.ZAdd(ctx, tagKey, redis.Z{Score: 1, Member: backend.entryKey("key")}).Err(); err != nil {
		t.Fatalf("ZAdd expired score failed: %v", err)
	}
	backend.operation.Store(63)
	_, _, _ = backend.Get(ctx, "missing")
	registered, err := client.SIsMember(ctx, backend.registryKey(), tagKey).Result()
	if err != nil {
		t.Fatalf("SIsMember failed: %v", err)
	}
	if registered {
		t.Fatal("periodic pipelined prune did not unregister empty tag")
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

func TestRedisInvalidateTagContainingNewline(t *testing.T) {
	_, backend := setupRedisCacheTest(t)
	ctx := context.Background()
	tag := "group\nwith newline"

	if err := backend.Set(ctx, "key", []byte("value"), 0, []string{tag}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := backend.InvalidateTags(ctx, tag); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	if _, found, _ := backend.Get(ctx, "key"); found {
		t.Fatal("newline tag did not invalidate value")
	}
}
