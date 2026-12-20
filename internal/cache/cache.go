// Package cache is distkv's in-memory cache: a key-value map with a size limit.
//
// When the cache is full, adding a new key evicts the LEAST RECENTLY USED
// key: the one that has gone longest without a Get or Put. Recently used
// data tends to be used again soon, so it's the data worth keeping.
//
// # How LRU works: a map plus a doubly linked list
//
// The list keeps keys in order of use. The map finds any key's list
// element in O(1), so every operation is O(1):
//
//	items (map)            order (doubly linked list)
//	"c" ─────────────┐
//	"a" ───────┐     │     front (most recent)              back (least recent)
//	"b" ──┐    │     └───► [c:3] ◄──► [a:1] ◄──► [b:2]
//	      │    └─────────────────────────┘          ▲
//	      └─────────────────────────────────────────┘
//
//	Get("b")  → move b's element to the front:      [b] [c] [a]
//	Put("d")  → full? remove the back element (a), then push d to the front:
//	                                                 [d] [b] [c]
package cache

import (
	"container/list"
	"errors"
	"sync"

	"github.com/tushar0454/distKV/internal/kv"
)

// ErrInvalidCapacity is returned by New when capacity < 1.
var ErrInvalidCapacity = errors.New("cache: capacity must be at least 1")

// entry is what each list element holds. The key is stored here too, because
// when we evict the back element we must also delete its key from the map.
type entry struct {
	key   string
	value []byte
}

// Cache is a fixed-capacity LRU cache. It implements kv.Store.
type Cache struct {
	mu       sync.RWMutex
	capacity int
	items    map[string]*list.Element
	order    *list.List
}

// Compile-time check: a Cache can be used anywhere a kv.Store is expected.
var _ kv.Store = (*Cache)(nil)

func New(capacity int) (*Cache, error) {
	if capacity < 1 {
		return nil, ErrInvalidCapacity
	}

	return &Cache{
		capacity: capacity,
		items:    make(map[string]*list.Element),
		order:    list.New(),
	}, nil
}

// Get returns a copy of the value for key and marks key as most recently used.
func (c *Cache) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)

	entry := el.Value.(*entry)
	valueCopy := make([]byte, len(entry.value))
	copy(valueCopy, entry.value)
	return valueCopy, true
}

// Put stores a copy of value under key and marks it most recently used.
// If key is new and the cache is full, the least recently used key is evicted.
func (c *Cache) Put(key string, value []byte) error {

	if key == "" {
		return kv.ErrEmptyKey
	}

	q := make([]byte, len(value))
	copy(q, value)

	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if ok {
		el.Value.(*entry).value = q
		c.order.MoveToFront(el)
		return nil
	}

	if c.order.Len() >= c.capacity {
		c.evictOldest()
	}

	el = c.order.PushFront(&entry{
		key:   key,
		value: q,
	})
	c.items[key] = el
	return nil
}

// Delete removes key. It reports whether the key existed.
func (c *Cache) Delete(key string) (bool, error) {
	if key == "" {
		return false, kv.ErrEmptyKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	el, ok := c.items[key]
	if !ok {
		return false, nil
	}

	c.order.Remove(el)
	delete(c.items, el.Value.(*entry).key)
	return true, nil
}

// Len returns the number of keys in the cache.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

func (c *Cache) Keys() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	keys := make([]string, 0, c.order.Len())
	for el := c.order.Front(); el != nil; el = el.Next() {
		e := el.Value.(*entry)
		keys = append(keys, e.key)
	}

	return keys
}

func (c *Cache) evictOldest() {

	el := c.order.Back()
	if el == nil {
		return
	}
	c.order.Remove(el)
	delete(c.items, el.Value.(*entry).key)
}
