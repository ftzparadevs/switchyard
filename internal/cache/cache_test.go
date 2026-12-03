package cache

import (
	"testing"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
)

func TestLRUEvictionAndTTL(t *testing.T) {
	now := time.Unix(0, 0)
	c := New(2, time.Minute)
	c.now = func() time.Time { return now }
	r := &api.ChatResponse{ID: "x"}

	c.Put("a", r)
	c.Put("b", r)
	c.Get("a") // a is now most recent
	c.Put("c", r)
	if _, ok := c.Get("b"); ok {
		t.Fatal("b was least recently used and should be evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a should survive")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := c.Get("a"); ok || c.Len() != 1 {
		t.Fatal("expired entry should be dropped on read")
	}
}

func TestKeyAndCacheable(t *testing.T) {
	zero, warm := 0.0, 0.7
	a := &api.ChatRequest{Model: "x", Temperature: &zero, Messages: []api.Message{{Role: "user", Content: "hi"}}, User: "u1"}
	b := *a
	b.User = "u2"
	if Key("fast", a) != Key("fast", &b) {
		t.Fatal("user id must not split the cache")
	}
	if Key("fast", a) == Key("smart", a) {
		t.Fatal("different aliases must not share entries")
	}
	if !Cacheable(a) {
		t.Fatal("temperature 0 is cacheable")
	}
	b.Temperature = &warm
	if Cacheable(&b) || Cacheable(&api.ChatRequest{}) {
		t.Fatal("sampled or unspecified temperature is not cacheable")
	}
}
