package cache

import (
	"container/list"
	"context"
	"sync"
	"time"
)

const (
	// DefaultMemoryMaxEntries bounds the default in-memory backend. A non-positive
	// limit in NewMemoryWithLimit means unbounded storage.
	DefaultMemoryMaxEntries = 1024
	// GlobalGenerationTag is tracked for every cache publication so explicit key
	// deletion also prevents an in-flight stale read from being republished.
	GlobalGenerationTag = "neat:cache:generation:global"
)

type memoryEntry struct {
	value     []byte
	expiresAt time.Time
	tags      []string
	version   uint64
	element   *list.Element
	timer     *time.Timer
}

// Memory is an in-process cache backend. It is the default backend used when
// no external backend is configured. Entries are evicted in least-recently-used
// order once the configured bound is reached.
type Memory struct {
	mu          sync.Mutex
	entries     map[string]memoryEntry
	tagIndex    map[string]map[string]struct{}
	generations map[string]uint64
	order       *list.List
	maxEntries  int
	nextVersion uint64
	now         func() time.Time
}

// NewMemory creates an in-memory cache backend bounded to DefaultMemoryMaxEntries.
func NewMemory() *Memory {
	return NewMemoryWithLimit(DefaultMemoryMaxEntries)
}

// NewMemoryWithLimit creates an in-memory cache backend with the given maximum
// entry count. A non-positive maxEntries value means unbounded storage.
func NewMemoryWithLimit(maxEntries int) *Memory {
	return &Memory{
		entries:     make(map[string]memoryEntry),
		tagIndex:    make(map[string]map[string]struct{}),
		generations: make(map[string]uint64),
		order:       list.New(),
		maxEntries:  maxEntries,
		now:         time.Now,
	}
}

func (m *Memory) Get(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[key]
	if !ok {
		return nil, false, nil
	}
	if !entry.expiresAt.IsZero() && !m.now().Before(entry.expiresAt) {
		m.removeKeyLocked(key)
		return nil, false, nil
	}
	m.order.MoveToBack(entry.element)
	value := append([]byte(nil), entry.value...)
	return value, true, nil
}

func (m *Memory) Set(_ context.Context, key string, value []byte, ttl time.Duration, tags []string) error {
	m.mu.Lock()
	m.setLocked(key, value, ttl, tags)
	m.mu.Unlock()
	return nil
}

func (m *Memory) setLocked(key string, value []byte, ttl time.Duration, tags []string) {
	m.removeKeyLocked(key)
	m.nextVersion++
	entry := memoryEntry{
		value:   append([]byte(nil), value...),
		tags:    append([]string(nil), tags...),
		version: m.nextVersion,
	}
	entry.element = m.order.PushBack(key)
	m.entries[key] = entry
	for _, tag := range tags {
		if m.tagIndex[tag] == nil {
			m.tagIndex[tag] = make(map[string]struct{})
		}
		m.tagIndex[tag][key] = struct{}{}
	}
	if ttl > 0 {
		entry.expiresAt = m.now().Add(ttl)
		version := entry.version
		entry.timer = time.AfterFunc(ttl, func() {
			m.expireVersion(key, version)
		})
		m.entries[key] = entry
	}
	for m.maxEntries > 0 && len(m.entries) > m.maxEntries {
		front := m.order.Front()
		if front == nil {
			break
		}
		m.removeKeyLocked(front.Value.(string))
	}
}

func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	m.generations[GlobalGenerationTag]++
	m.removeKeyLocked(key)
	m.mu.Unlock()
	return nil
}

func (m *Memory) InvalidateTags(_ context.Context, tags ...string) error {
	m.mu.Lock()
	m.generations[GlobalGenerationTag]++
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		m.generations[tag]++
		for key := range m.tagIndex[tag] {
			m.removeKeyLocked(key)
		}
		delete(m.tagIndex, tag)
	}
	m.mu.Unlock()
	return nil
}

// Generations returns the current generation for each dependency tag. Tags that
// have never been invalidated have generation zero.
func (m *Memory) Generations(_ context.Context, tags ...string) (map[string]uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make(map[string]uint64, len(tags))
	for _, tag := range tags {
		result[tag] = m.generations[tag]
	}
	return result, nil
}

// SetIfGenerations atomically publishes an entry only when every dependency
// generation still matches expected.
func (m *Memory) SetIfGenerations(_ context.Context, key string, value []byte, ttl time.Duration, tags []string, expected map[string]uint64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for tag, generation := range expected {
		if m.generations[tag] != generation {
			return false, nil
		}
	}
	m.setLocked(key, value, ttl, tags)
	return true, nil
}

func (m *Memory) expireVersion(key string, version uint64) {
	m.mu.Lock()
	entry, ok := m.entries[key]
	if ok && entry.version == version {
		m.removeKeyLocked(key)
	}
	m.mu.Unlock()
}

func (m *Memory) removeKeyLocked(key string) {
	entry, ok := m.entries[key]
	if !ok {
		return
	}
	delete(m.entries, key)
	if entry.timer != nil {
		entry.timer.Stop()
	}
	if entry.element != nil {
		m.order.Remove(entry.element)
	}
	for _, tag := range entry.tags {
		delete(m.tagIndex[tag], key)
		if len(m.tagIndex[tag]) == 0 {
			delete(m.tagIndex, tag)
		}
	}
}

// Len reports the number of unexpired entries. It is primarily useful in tests.
func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for key, entry := range m.entries {
		if !entry.expiresAt.IsZero() && !now.Before(entry.expiresAt) {
			m.removeKeyLocked(key)
		}
	}
	return len(m.entries)
}
