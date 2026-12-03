// Package kv is the state machine at the heart of distkv: an in-memory
// key-value map.
//
// Everything else in the project (the write-ahead log, replication, Raft)
// exists to feed this map the same sequence of changes on every node. If every
// node starts empty and applies the same changes in the same order, every node
// ends up with the same data.
//
// Rules this package must follow (the tests check every one):
//
//  1. Keys must be non-empty. An empty key returns ErrEmptyKey.
//  2. An empty value is a real value: Put("k", nil) then Get("k") returns
//     an empty, non-nil slice and ok == true. "Missing" and "empty" are different.
//  3. The map never shares memory with callers. Put stores a copy of the value,
//     and Get returns a copy. (Why? Go slices point to shared memory; see
//     https://go.dev/blog/slices-intro)
//  4. All methods are safe to call from many goroutines at once.
package kv

import (
	"errors"
	"sync"
)

// ErrEmptyKey is returned when a key is the empty string.
var ErrEmptyKey = errors.New("kv: key must not be empty")

type Store interface {
	Get(key string) (value []byte, ok bool)
	Put(key string, value []byte) error
	Delete(key string) (existed bool, err error)
	Len() int
}

// Map is an in-memory, concurrency-safe Store.
type Map struct {
	mu   sync.RWMutex
	data map[string][]byte
}

// Compile-time check that *Map implements Store.
var _ Store = (*Map)(nil)

func New() *Map {
	return &Map{data: make(map[string][]byte)}
}

// Get returns a copy of the value stored under key
func (m *Map) Get(key string) ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if v, ok := m.data[key]; ok {
		c := make([]byte, len(v))
		copy(c, v)
		return c, true
	}
	return nil, false
}

// Put stores a copy of value under key, replacing any previous value.
func (m *Map) Put(key string, value []byte) error {
	if key == "" {
		return ErrEmptyKey
	}

	c := make([]byte, len(value))
	copy(c, value)

	m.mu.Lock()
	defer m.mu.Unlock()

	m.data[key] = c

	return nil
}

// Delete removes key. It reports whether the key existed.
func (m *Map) Delete(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	_, existed := m.data[key]

	if existed {
		delete(m.data, key)
	}

	return existed, nil
}

// Len returns the number of keys.
func (m *Map) Len() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return len(m.data)
}
