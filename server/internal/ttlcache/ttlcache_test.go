package ttlcache

import (
	"testing"
	"time"
)

func TestCache(t *testing.T) {
	now := time.Unix(1000, 0)
	c := New[string, int](time.Minute, func() time.Time { return now })
	c.Set("a", 1)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("Get(a) = %v, %v", v, ok)
	}
	if _, ok := c.Get("b"); ok {
		t.Fatal("Get(b) found a value")
	}
	now = now.Add(time.Minute)
	if _, ok := c.Get("a"); ok {
		t.Fatal("expired entry returned")
	}
	c.Set("b", 2) // sweeps: a expired
	if c.Len() != 1 {
		t.Fatalf("expired entry not evicted: %d entries", c.Len())
	}
	c.Set("c", 3)
	c.DeleteFunc(func(k string) bool { return k == "b" })
	if _, ok := c.Get("b"); ok || c.Len() != 1 {
		t.Fatal("DeleteFunc kept b")
	}
}
