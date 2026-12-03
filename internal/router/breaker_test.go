package router

import (
	"testing"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
)

func req(s string) *api.ChatRequest {
	return &api.ChatRequest{Messages: []api.Message{{Role: "user", Content: s}}}
}

func TestBreakerLifecycle(t *testing.T) {
	now := time.Unix(0, 0)
	b := NewBreaker(2, 10*time.Second)
	b.now = func() time.Time { return now }

	b.Record(false)
	if !b.Allow() || b.State() != Closed {
		t.Fatal("one failure must not open")
	}
	b.Record(false)
	if b.State() != Open || b.Allow() {
		t.Fatal("two failures must open and reject")
	}

	now = now.Add(11 * time.Second)
	if !b.Allow() || b.State() != HalfOpen {
		t.Fatal("after cooldown one probe goes through")
	}
	if b.Allow() {
		t.Fatal("only one probe at a time while half-open")
	}
	b.Record(false)
	if b.State() != Open {
		t.Fatal("failed probe re-opens")
	}

	now = now.Add(11 * time.Second)
	b.Allow()
	b.Record(true)
	if b.State() != Closed || !b.Allow() {
		t.Fatal("successful probe closes")
	}
}
