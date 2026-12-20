package cache

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"

	"github.com/tushar0454/distKV/internal/kv"
)

func mustNew(t testing.TB, capacity int) *Cache {
	t.Helper()
	c, err := New(capacity)
	if err != nil {
		t.Fatalf("New(%d): %v", capacity, err)
	}
	return c
}

func put(t testing.TB, c *Cache, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if err := c.Put(k, []byte("v-"+k)); err != nil {
			t.Fatalf("Put(%q): %v", k, err)
		}
	}
}

func has(c *Cache, key string) bool { _, ok := c.Get(key); return ok }

func wantKeys(t *testing.T, c *Cache, want ...string) {
	t.Helper()
	if got := c.Keys(); !slices.Equal(got, want) {
		t.Fatalf("Keys() = %v; want %v (most recent first)", got, want)
	}
}

// ---------------------------------------------------------------------------
// Part 1: basics, the same contract as kv.Map

func TestNewRejectsBadCapacity(t *testing.T) {
	for _, n := range []int{0, -1} {
		if _, err := New(n); !errors.Is(err, ErrInvalidCapacity) {
			t.Errorf("New(%d) err = %v; want ErrInvalidCapacity", n, err)
		}
	}
}

func TestPutGetDelete(t *testing.T) {
	c := mustNew(t, 10)
	if _, ok := c.Get("missing"); ok {
		t.Fatal("Get(missing) reported present")
	}
	c.Put("k", []byte("v1"))
	c.Put("k", []byte("v2"))
	if v, ok := c.Get("k"); !ok || string(v) != "v2" {
		t.Fatalf("Get = %q, %v; want v2, true", v, ok)
	}
	if c.Len() != 1 {
		t.Fatalf("Len = %d; want 1", c.Len())
	}
	if existed, err := c.Delete("k"); !existed || err != nil {
		t.Fatalf("Delete(existing) = %v, %v; want true, nil", existed, err)
	}
	if existed, _ := c.Delete("k"); existed {
		t.Fatal("Delete(missing) = true; want false")
	}
	if c.Len() != 0 {
		t.Fatalf("Len = %d; want 0", c.Len())
	}
}

func TestKVStoreRules(t *testing.T) {
	c := mustNew(t, 10)
	if err := c.Put("", []byte("v")); !errors.Is(err, kv.ErrEmptyKey) {
		t.Errorf("Put(\"\") err = %v; want kv.ErrEmptyKey", err)
	}
	if _, err := c.Delete(""); !errors.Is(err, kv.ErrEmptyKey) {
		t.Errorf("Delete(\"\") err = %v; want kv.ErrEmptyKey", err)
	}
	c.Put("empty", nil)
	if v, ok := c.Get("empty"); !ok || v == nil || len(v) != 0 {
		t.Errorf("Get(empty value) = %#v, %v; want []byte{}, true", v, ok)
	}
	buf := []byte("original")
	c.Put("k", buf)
	copy(buf, "XXXXXXXX")
	v, _ := c.Get("k")
	if string(v) != "original" {
		t.Errorf("Put didn't copy: stored value became %q", v)
	}
	v[0] = 'X'
	if again, _ := c.Get("k"); string(again) != "original" {
		t.Errorf("Get didn't copy: stored value became %q", again)
	}
}

// ---------------------------------------------------------------------------
// Part 2: eviction

func TestEvictsLeastRecentlyUsed(t *testing.T) {
	c := mustNew(t, 3)
	put(t, c, "a", "b", "c")
	put(t, c, "d") // full → "a" is the oldest

	if c.Len() != 3 {
		t.Fatalf("Len = %d; want 3 (capacity)", c.Len())
	}
	if has(c, "a") {
		t.Fatal(`"a" should have been evicted`)
	}
	for _, k := range []string{"b", "c", "d"} {
		if !has(c, k) {
			t.Fatalf("%q was evicted; only the oldest key should go", k)
		}
	}
}

func TestGetRefreshesRecency(t *testing.T) {
	c := mustNew(t, 3)
	put(t, c, "a", "b", "c")
	c.Get("a") // "a" is now the most recent; "b" is the oldest
	put(t, c, "d")

	if !has(c, "a") {
		t.Fatal(`"a" was evicted even though it was just read`)
	}
	if has(c, "b") {
		t.Fatal(`"b" should have been evicted`)
	}
}

func TestUpdateRefreshesRecencyAndDoesNotEvict(t *testing.T) {
	c := mustNew(t, 3)
	put(t, c, "a", "b", "c")
	c.Put("a", []byte("new")) // update: no eviction, "a" becomes most recent

	if c.Len() != 3 {
		t.Fatalf("Len = %d after update; want 3", c.Len())
	}
	wantKeys(t, c, "a", "c", "b")

	put(t, c, "d") // now "b" is the oldest
	if has(c, "b") {
		t.Fatal(`"b" should have been evicted`)
	}
	if v, _ := c.Get("a"); string(v) != "new" {
		t.Fatalf("a = %q; want new", v)
	}
}

func TestDeleteFreesSpace(t *testing.T) {
	c := mustNew(t, 2)
	put(t, c, "a", "b")
	c.Delete("a")
	put(t, c, "c") // there's room now: nothing should be evicted

	if !has(c, "b") || !has(c, "c") {
		t.Fatalf("after delete+put, Keys = %v; want b and c", c.Keys())
	}
}

func TestKeysOrder(t *testing.T) {
	c := mustNew(t, 5)
	put(t, c, "a", "b", "c")
	wantKeys(t, c, "c", "b", "a")
	c.Get("a")
	wantKeys(t, c, "a", "c", "b")
	c.Get("missing") // a miss changes nothing
	wantKeys(t, c, "a", "c", "b")
}

func TestCapacityOne(t *testing.T) {
	c := mustNew(t, 1)
	put(t, c, "a", "b")
	wantKeys(t, c, "b")
}

// ---------------------------------------------------------------------------
// Part 3: model-based test
//
// We run 20,000 random operations on your Cache AND on a deliberately simple
// (slow, obviously correct) model, and check they always agree. This finds
// bugs that hand-written examples miss, e.g. forgetting to delete from the
// map on eviction. Real databases are tested this way.

type model struct {
	cap   int
	order []string // most recent first
	vals  map[string]string
}

func (m *model) touch(k string) {
	m.order = slices.DeleteFunc(m.order, func(x string) bool { return x == k })
	m.order = slices.Insert(m.order, 0, k)
}
func (m *model) get(k string) (string, bool) {
	v, ok := m.vals[k]
	if ok {
		m.touch(k)
	}
	return v, ok
}
func (m *model) put(k, v string) {
	if _, ok := m.vals[k]; !ok && len(m.order) == m.cap {
		oldest := m.order[len(m.order)-1]
		m.order = m.order[:len(m.order)-1]
		delete(m.vals, oldest)
	}
	m.vals[k] = v
	m.touch(k)
}
func (m *model) del(k string) bool {
	_, ok := m.vals[k]
	delete(m.vals, k)
	m.order = slices.DeleteFunc(m.order, func(x string) bool { return x == k })
	return ok
}

func TestMatchesModel(t *testing.T) {
	const capacity, keySpace, ops = 8, 20, 20_000
	c := mustNew(t, capacity)
	m := &model{cap: capacity, vals: map[string]string{}}
	rng := rand.New(rand.NewSource(42)) // fixed seed: failures are reproducible

	for i := 0; i < ops; i++ {
		k := fmt.Sprintf("k%d", rng.Intn(keySpace))
		switch op := rng.Intn(10); {
		case op < 4: // 40% Get
			gv, gok := c.Get(k)
			mv, mok := m.get(k)
			if gok != mok || string(gv) != mv {
				t.Fatalf("op %d: Get(%s) = %q, %v; model says %q, %v", i, k, gv, gok, mv, mok)
			}
		case op < 9: // 50% Put
			v := fmt.Sprintf("v%d", i)
			c.Put(k, []byte(v))
			m.put(k, v)
		default: // 10% Delete
			gok, _ := c.Delete(k)
			if mok := m.del(k); gok != mok {
				t.Fatalf("op %d: Delete(%s) = %v; model says %v", i, k, gok, mok)
			}
		}
		if got := c.Keys(); !slices.Equal(got, m.order) {
			t.Fatalf("op %d: Keys() = %v; model says %v", i, got, m.order)
		}
		if c.Len() != len(m.order) {
			t.Fatalf("op %d: Len = %d; model says %d", i, c.Len(), len(m.order))
		}
	}
}

// ---------------------------------------------------------------------------
// Part 4: concurrency (run with -race; `make test` does)

func TestConcurrentAccess(t *testing.T) {
	const capacity = 100
	c := mustNew(t, capacity)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				k := fmt.Sprintf("k%d", (w*7919+i)%300)
				switch i % 4 {
				case 0, 1:
					c.Put(k, []byte(k))
				case 2:
					if v, ok := c.Get(k); ok && string(v) != k {
						t.Errorf("Get(%s) = %q", k, v)
						return
					}
				case 3:
					c.Delete(k)
				}
				if n := c.Len(); n > capacity {
					t.Errorf("Len = %d exceeds capacity %d", n, capacity)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	if n, keys := c.Len(), len(c.Keys()); n != keys {
		t.Fatalf("Len = %d but Keys has %d entries: map and list disagree", n, keys)
	}
}

// ---------------------------------------------------------------------------
// Benchmarks: `go test -bench=. ./internal/cache ./internal/kv`
//
// Compare BenchmarkGetParallel here with kv's. kv.Map lets readers share an
// RLock; the LRU cache can't (Get moves elements), so every Get waits its
// turn. That gap is what 1.4 (sharded locks) fixes.

func BenchmarkPutWithEviction(b *testing.B) {
	c := mustNew(b, 1000)
	val := make([]byte, 100)
	for i := 0; i < b.N; i++ {
		c.Put(fmt.Sprintf("key-%d", i%5000), val) // 5000 keys into 1000 slots
	}
}

func BenchmarkGetParallel(b *testing.B) {
	c := mustNew(b, 10000)
	for i := 0; i < 10000; i++ {
		c.Put(fmt.Sprintf("key-%d", i), make([]byte, 100))
	}
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			c.Get(fmt.Sprintf("key-%d", i%10000))
			i++
		}
	})
}
