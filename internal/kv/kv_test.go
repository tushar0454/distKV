package kv

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestGetMissingKey(t *testing.T) {
	m := New()
	v, ok := m.Get("nope")
	if ok || v != nil {
		t.Fatalf("Get(missing) = %q, %v; want nil, false", v, ok)
	}
}

func TestPutThenGet(t *testing.T) {
	m := New()
	if err := m.Put("greeting", []byte("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	v, ok := m.Get("greeting")
	if !ok || string(v) != "hello" {
		t.Fatalf("Get = %q, %v; want %q, true", v, ok, "hello")
	}
}

func TestPutOverwrites(t *testing.T) {
	m := New()
	m.Put("k", []byte("v1"))
	m.Put("k", []byte("v2"))
	if v, _ := m.Get("k"); string(v) != "v2" {
		t.Fatalf("Get = %q; want v2", v)
	}
	if m.Len() != 1 {
		t.Fatalf("Len = %d; want 1 (overwrite must not add a key)", m.Len())
	}
}

func TestDelete(t *testing.T) {
	m := New()
	m.Put("k", []byte("v"))

	existed, err := m.Delete("k")
	if err != nil || !existed {
		t.Fatalf("Delete(existing) = %v, %v; want true, nil", existed, err)
	}
	if _, ok := m.Get("k"); ok {
		t.Fatal("key still present after Delete")
	}

	existed, err = m.Delete("k")
	if err != nil || existed {
		t.Fatalf("Delete(missing) = %v, %v; want false, nil", existed, err)
	}
}

func TestLen(t *testing.T) {
	m := New()
	if m.Len() != 0 {
		t.Fatalf("new map Len = %d; want 0", m.Len())
	}
	m.Put("a", []byte("1"))
	m.Put("b", []byte("2"))
	m.Delete("a")
	if m.Len() != 1 {
		t.Fatalf("Len = %d; want 1", m.Len())
	}
}

func TestEmptyKeyIsRejected(t *testing.T) {
	m := New()
	if err := m.Put("", []byte("v")); !errors.Is(err, ErrEmptyKey) {
		t.Errorf("Put(\"\") err = %v; want ErrEmptyKey", err)
	}
	if _, err := m.Delete(""); !errors.Is(err, ErrEmptyKey) {
		t.Errorf("Delete(\"\") err = %v; want ErrEmptyKey", err)
	}
	if m.Len() != 0 {
		t.Errorf("Len = %d after rejected Put; want 0", m.Len())
	}
}

// Rule 2: "present with an empty value" is not the same as "missing".
func TestEmptyValueIsStored(t *testing.T) {
	m := New()
	for _, empty := range [][]byte{nil, {}} {
		if err := m.Put("k", empty); err != nil {
			t.Fatalf("Put(empty) err = %v", err)
		}
		v, ok := m.Get("k")
		if !ok {
			t.Fatalf("Put(%#v): key reported missing; want present", empty)
		}
		if v == nil || len(v) != 0 {
			t.Fatalf("Put(%#v): Get = %#v; want empty non-nil slice", empty, v)
		}
	}
}

// Rule 3a: changing the caller's slice after Put must not change stored data.
func TestPutCopiesValue(t *testing.T) {
	m := New()
	buf := []byte("original")
	m.Put("k", buf)
	copy(buf, "XXXXXXXX")

	if v, _ := m.Get("k"); string(v) != "original" {
		t.Fatalf("stored value changed to %q after caller modified its slice", v)
	}
}

// Rule 3b: changing the slice returned by Get must not change stored data.
func TestGetReturnsCopy(t *testing.T) {
	m := New()
	m.Put("k", []byte("original"))
	v, _ := m.Get("k")
	v[0] = 'X'

	if again, _ := m.Get("k"); string(again) != "original" {
		t.Fatalf("stored value changed to %q after caller modified Get's result", again)
	}
}

// Rule 4: run with -race (make test does). Without locking, this test either
// crashes with "concurrent map writes" or the race detector reports it.
func TestConcurrentAccess(t *testing.T) {
	m := New()
	const workers, perWorker = 16, 500

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				key := fmt.Sprintf("w%d-k%d", w, i)
				if err := m.Put(key, []byte(key)); err != nil {
					t.Errorf("Put: %v", err)
					return
				}
				if v, ok := m.Get(key); !ok || string(v) != key {
					t.Errorf("Get(%s) = %q, %v", key, v, ok)
					return
				}
				m.Len()
				if i%2 == 0 {
					m.Delete(key)
				}
			}
		}(w)
	}
	wg.Wait()

	if want := workers * perWorker / 2; m.Len() != want {
		t.Fatalf("Len = %d; want %d", m.Len(), want)
	}
}

// Benchmarks: run with `go test -bench=. ./internal/kv`.
// Record the numbers in your design note. You'll compare against them
// once the WAL (1.2) and group commit (1.4) are in place.
func BenchmarkPut(b *testing.B) {
	m := New()
	val := make([]byte, 100)
	for i := 0; i < b.N; i++ {
		m.Put(fmt.Sprintf("key-%d", i%10000), val)
	}
}

func BenchmarkGetParallel(b *testing.B) {
	m := New()
	for i := 0; i < 10000; i++ {
		m.Put(fmt.Sprintf("key-%d", i), make([]byte, 100))
	}
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			m.Get(fmt.Sprintf("key-%d", i%10000))
			i++
		}
	})
}
