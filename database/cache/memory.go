package cache

import (
	"context"
	"sync"
	"time"
)

type memoryEntry struct {
	value     []byte
	expiresAt time.Time
	tags      []string
}

// Memory is an in-process cache backend. It is the default backend used when
// no external backend is configured.
type Memory struct {
	mu       sync.RWMutex
	entries  map[string]memoryEntry
	tagIndex map[string]map[string]struct{}
	now      func() time.Time
}

// NewMemory creates an empty in-memory cache backend.
func NewMemory() *Memory {
	return &Memory{
		entries:  make(map[string]memoryEntry),
		tagIndex: make(map[string]map[string]struct{}),
		now:      time.Now,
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
	value := append([]byte(nil), entry.value...)
	return value, true, nil
}

func (m *Memory) Set(_ context.Context, key string, value []byte, ttl time.Duration, tags []string) error {
	entry := memoryEntry{
		value: append([]byte(nil), value...),
		tags:  append([]string(nil), tags...),
	}
	if ttl > 0 {
		entry.expiresAt = m.now().Add(ttl)
	}

	m.mu.Lock()
	m.removeKeyLocked(key)
	m.entries[key] = entry
	for _, tag := range tags {
		if m.tagIndex[tag] == nil {
			m.tagIndex[tag] = make(map[string]struct{})
		}
		m.tagIndex[tag][key] = struct{}{}
	}
	m.mu.Unlock()
	return nil
}

func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	m.removeKeyLocked(key)
	m.mu.Unlock()
	return nil
}

func (m *Memory) InvalidateTags(_ context.Context, tags ...string) error {
	m.mu.Lock()
	for _, tag := range tags {
		for key := range m.tagIndex[tag] {
			m.removeKeyLocked(key)
		}
		delete(m.tagIndex, tag)
	}
	m.mu.Unlock()
	return nil
}

func (m *Memory) removeKeyLocked(key string) {
	entry, ok := m.entries[key]
	if !ok {
		return
	}
	delete(m.entries, key)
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
