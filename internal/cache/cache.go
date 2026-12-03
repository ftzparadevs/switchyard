// Package cache is an exact-match LRU response cache with TTL.
package cache

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
)

type entry struct {
	key     string
	value   *api.ChatResponse
	expires time.Time
}

// LRU evicts the least recently used entry when full and drops entries past their TTL.
type LRU struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	ll    *list.List
	items map[string]*list.Element
	now   func() time.Time
}

func New(maxEntries int, ttl time.Duration) *LRU {
	return &LRU{max: maxEntries, ttl: ttl, ll: list.New(), items: map[string]*list.Element{}, now: time.Now}
}

// Key hashes everything that changes the answer. The resolved alias is part of it so
// two aliases pointing at different models never share entries.
func Key(alias string, req *api.ChatRequest) string {
	r := *req
	r.Model, r.Stream, r.User = alias, false, ""
	b, _ := json.Marshal(r)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Cacheable: only deterministic requests. A cached reply to temperature 0.9 would
// silently remove the randomness the caller asked for.
func Cacheable(req *api.ChatRequest) bool {
	return !req.Stream && req.Temperature != nil && *req.Temperature == 0
}

func (c *LRU) Get(key string) (*api.ChatResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*entry)
	if c.now().After(e.expires) {
		c.ll.Remove(el)
		delete(c.items, key)
		return nil, false
	}
	c.ll.MoveToFront(el)
	return e.value, true
}

func (c *LRU) Put(key string, v *api.ChatResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value = &entry{key, v, c.now().Add(c.ttl)}
		c.ll.MoveToFront(el)
		return
	}
	c.items[key] = c.ll.PushFront(&entry{key, v, c.now().Add(c.ttl)})
	if c.ll.Len() > c.max {
		old := c.ll.Back()
		c.ll.Remove(old)
		delete(c.items, old.Value.(*entry).key)
	}
}

func (c *LRU) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
