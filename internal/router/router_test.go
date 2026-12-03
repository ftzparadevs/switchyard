package router

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/ftzparadevs/switchyard/internal/provider"
)

func newRouter(provs ...provider.Provider) *Router {
	m := map[string]provider.Provider{}
	b := map[string]*Breaker{}
	for _, p := range provs {
		m[p.Name()] = p
		b[p.Name()] = NewBreaker(3, time.Minute)
	}
	return &Router{Providers: m, Breakers: b, MaxAttempts: 2, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestFallbackOnRetryableError(t *testing.T) {
	down := &provider.Mock{ProviderName: "down", FailStatus: 503}
	up := &provider.Mock{ProviderName: "up"}
	r := newRouter(down, up)
	var fell bool
	r.Hooks.Fallback = func(from, to Target) { fell = from.Provider == down && to.Provider == up }

	_, res, err := r.Chat(context.Background(), []Target{{down, "m"}, {up, "m"}}, req("hi"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Target.Provider != up || res.Attempts != 3 || !fell {
		t.Fatalf("want served by up after 2 failed attempts, got %s after %d (fallback hook %v)", res.Target, res.Attempts, fell)
	}
}

func TestNonRetryableStopsImmediately(t *testing.T) {
	bad := &provider.Mock{ProviderName: "bad", FailStatus: 400}
	up := &provider.Mock{ProviderName: "up"}
	r := newRouter(bad, up)
	_, res, err := r.Chat(context.Background(), []Target{{bad, "m"}, {up, "m"}}, req("hi"))
	var ue *provider.UpstreamError
	if !errors.As(err, &ue) || ue.Status != 400 || res.Attempts != 1 {
		t.Fatalf("want one attempt and the 400 back, got attempts=%d err=%v", res.Attempts, err)
	}
	if r.Breakers["bad"].State() != Closed {
		t.Fatal("a 4xx must not count against the provider's breaker")
	}
}

func TestOpenBreakerSkipsTarget(t *testing.T) {
	down := &provider.Mock{ProviderName: "down", FailStatus: 500}
	up := &provider.Mock{ProviderName: "up"}
	r := newRouter(down, up)
	r.MaxAttempts = 1
	ts := []Target{{down, "m"}, {up, "m"}}
	for i := 0; i < 3; i++ {
		r.Chat(context.Background(), ts, req("hi"))
	}
	if r.Breakers["down"].State() != Open {
		t.Fatal("breaker should be open after 3 failures")
	}
	_, res, err := r.Chat(context.Background(), ts, req("hi"))
	if err != nil || res.Attempts != 1 || res.Target.Provider != up {
		t.Fatalf("open breaker should send traffic straight to up, got attempts=%d err=%v", res.Attempts, err)
	}
}

func TestAllTargetsFail(t *testing.T) {
	a := &provider.Mock{ProviderName: "a", FailStatus: 502}
	r := newRouter(a)
	_, _, err := r.Chat(context.Background(), []Target{{a, "m"}}, req("hi"))
	var af *AllFailedError
	if !errors.As(err, &af) {
		t.Fatalf("want AllFailedError, got %v", err)
	}
}

func TestResolve(t *testing.T) {
	a := &provider.Mock{ProviderName: "a"}
	r := newRouter(a)
	r.Routes = map[string][]Target{"fast": {{a, "x"}}}
	if ts, _ := r.Resolve("fast"); len(ts) != 1 || ts[0].Model != "x" {
		t.Fatal("alias not resolved")
	}
	if ts, _ := r.Resolve("a/some-model"); len(ts) != 1 || ts[0].Model != "some-model" {
		t.Fatal("provider/model passthrough not resolved")
	}
	if _, err := r.Resolve("nope"); !errors.Is(err, ErrUnknownModel) {
		t.Fatal("unknown model should error")
	}
}

func TestBackoffIsBounded(t *testing.T) {
	r := &Router{BaseBackoff: 100 * time.Millisecond, MaxBackoff: time.Second}
	for i := 0; i < 40; i++ { // large i overflows the shift; must still clamp
		if d := r.backoff(i); d < 0 || d > time.Second {
			t.Fatalf("backoff(%d) = %v out of [0, 1s]", i, d)
		}
	}
}
