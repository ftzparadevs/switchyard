package ratelimit

import (
	"testing"
	"time"
)

func TestTokenBucket(t *testing.T) {
	now := time.Unix(0, 0)
	l := New()
	l.now = func() time.Time { return now }

	for i := 0; i < 60; i++ {
		if ok, _ := l.Allow("k", 60); !ok {
			t.Fatalf("burst of 60 should pass, failed at %d", i)
		}
	}
	ok, wait := l.Allow("k", 60)
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("61st should wait ~1s, got ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Allow("other", 60); !ok {
		t.Fatal("keys must not share buckets")
	}
	now = now.Add(time.Second)
	if ok, _ := l.Allow("k", 60); !ok {
		t.Fatal("one token refills per second at 60 rpm")
	}
	if ok, _ := l.Allow("unlimited", 0); !ok {
		t.Fatal("rpm 0 means unlimited")
	}
}
