package cache

import (
	"context"
	"testing"
	"time"
)

func TestMemorySetGetDelete(t *testing.T) {
	ctx := context.Background()
	backend := NewMemory()
	if err := backend.Set(ctx, "key", []byte("value"), time.Minute, nil); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	value, found, err := backend.Get(ctx, "key")
	if err != nil || !found {
		t.Fatalf("Get failed: found=%v err=%v", found, err)
	}
	if string(value) != "value" {
		t.Fatalf("unexpected value %q", value)
	}

	value[0] = 'X'
	value, _, _ = backend.Get(ctx, "key")
	if string(value) != "value" {
		t.Fatal("stored value was aliased by caller")
	}

	if err := backend.Delete(ctx, "key"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	_, found, _ = backend.Get(ctx, "key")
	if found {
		t.Fatal("deleted key was still present")
	}
}

func TestMemoryTTL(t *testing.T) {
	ctx := context.Background()
	backend := NewMemory()
	backend.now = func() time.Time { return time.Unix(100, 0) }
	if err := backend.Set(ctx, "key", []byte("value"), time.Second, nil); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	backend.now = func() time.Time { return time.Unix(101, 0) }
	_, found, _ := backend.Get(ctx, "key")
	if found {
		t.Fatal("expired key was returned")
	}
}

func TestMemoryConditionalPublication(t *testing.T) {
	ctx := context.Background()
	backend := NewMemory()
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

func TestMemoryExpiryReclaimsEntryWithoutLookup(t *testing.T) {
	backend := NewMemory()
	if err := backend.Set(context.Background(), "key", []byte("value"), 10*time.Millisecond, []string{"tag"}); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		backend.mu.Lock()
		count := len(backend.entries)
		tagCount := len(backend.tagIndex)
		backend.mu.Unlock()
		if count == 0 && tagCount == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("expired entry and tag membership were not reclaimed")
}

func TestMemoryEvictsLeastRecentlyUsedEntry(t *testing.T) {
	ctx := context.Background()
	backend := NewMemoryWithLimit(2)
	_ = backend.Set(ctx, "one", []byte("1"), 0, nil)
	_ = backend.Set(ctx, "two", []byte("2"), 0, nil)
	if _, found, _ := backend.Get(ctx, "one"); !found {
		t.Fatal("one missing before eviction")
	}
	_ = backend.Set(ctx, "three", []byte("3"), 0, nil)
	if _, found, _ := backend.Get(ctx, "two"); found {
		t.Fatal("least recently used entry was not evicted")
	}
	if _, found, _ := backend.Get(ctx, "one"); !found {
		t.Fatal("recently used entry was evicted")
	}
}

func TestMemoryInvalidateTags(t *testing.T) {
	ctx := context.Background()
	backend := NewMemory()
	_ = backend.Set(ctx, "one", []byte("1"), 0, []string{"tag"})
	_ = backend.Set(ctx, "two", []byte("2"), 0, []string{"tag", "other"})
	_ = backend.Set(ctx, "three", []byte("3"), 0, []string{"other"})
	if err := backend.InvalidateTags(ctx, "tag"); err != nil {
		t.Fatalf("InvalidateTags failed: %v", err)
	}
	for _, key := range []string{"one", "two"} {
		if _, found, _ := backend.Get(ctx, key); found {
			t.Fatalf("%s was not invalidated", key)
		}
	}
	if _, found, _ := backend.Get(ctx, "three"); !found {
		t.Fatal("untagged entry was invalidated")
	}
}
