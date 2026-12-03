// Package router picks upstream targets for a model alias and handles retries,
// backoff and fallback across providers.
package router

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
	"github.com/ftzparadevs/switchyard/internal/provider"
)

// Target is one concrete (provider, model) pair an alias can resolve to.
type Target struct {
	Provider provider.Provider
	Model    string
}

func (t Target) String() string { return t.Provider.Name() + "/" + t.Model }

// Hooks lets the server observe routing without the router importing metrics.
type Hooks struct {
	Attempt  func(t Target, err error, d time.Duration)
	Fallback func(from, to Target)
	Breaker  func(provider string, s BreakerState)
}

type Router struct {
	Routes      map[string][]Target // alias -> ordered targets
	Providers   map[string]provider.Provider
	MaxAttempts int           // per target
	BaseBackoff time.Duration // first retry delay; doubles each attempt, full jitter
	MaxBackoff  time.Duration
	Breakers    map[string]*Breaker // by provider name
	Hooks       Hooks
	Log         *slog.Logger
}

var ErrUnknownModel = errors.New("unknown model")

// Resolve maps a request model to targets: a configured alias, or "provider/model".
func (r *Router) Resolve(model string) ([]Target, error) {
	if ts, ok := r.Routes[model]; ok {
		return ts, nil
	}
	for name, p := range r.Providers {
		if len(model) > len(name)+1 && model[:len(name)+1] == name+"/" {
			return []Target{{Provider: p, Model: model[len(name)+1:]}}, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownModel, model)
}

// AllFailedError carries the last upstream error so the server can map its status.
type AllFailedError struct{ Last error }

func (e *AllFailedError) Error() string { return "all targets failed: " + e.Last.Error() }
func (e *AllFailedError) Unwrap() error { return e.Last }

// Result reports which target finally served the request.
type Result struct {
	Target   Target
	Attempts int
}

// Do runs call against the targets in order. Each target gets up to MaxAttempts
// with exponential backoff; non-retryable errors (4xx) stop everything at once,
// because another provider would reject the same bad request.
func (r *Router) Do(ctx context.Context, targets []Target, call func(context.Context, Target) error) (Result, error) {
	var last error
	attempts := 0
	var prev *Target
	for _, t := range targets {
		br := r.Breakers[t.Provider.Name()]
		for i := 0; i < r.MaxAttempts; i++ {
			if br != nil && !br.Allow() {
				last = fmt.Errorf("%s: circuit open", t.Provider.Name())
				r.emitBreaker(t, br)
				break
			}
			if prev != nil && *prev != t && r.Hooks.Fallback != nil {
				r.Hooks.Fallback(*prev, t)
			}
			tt := t
			prev = &tt
			attempts++
			start := time.Now()
			err := call(ctx, t)
			if r.Hooks.Attempt != nil {
				r.Hooks.Attempt(t, err, time.Since(start))
			}
			if br != nil {
				// A 4xx is the caller's fault, not the provider's: don't trip the breaker on it.
				br.Record(err == nil || !provider.Retryable(err))
				r.emitBreaker(t, br)
			}
			if err == nil {
				return Result{Target: t, Attempts: attempts}, nil
			}
			last = err
			if !provider.Retryable(err) || errors.Is(err, provider.ErrStreamStarted) {
				return Result{Target: t, Attempts: attempts}, err
			}
			r.Log.Warn("upstream attempt failed", "target", t.String(), "attempt", i+1, "err", err)
			if i+1 < r.MaxAttempts {
				if err := sleep(ctx, r.backoff(i)); err != nil {
					return Result{Attempts: attempts}, err
				}
			}
		}
	}
	if last == nil {
		last = errors.New("no targets")
	}
	return Result{Attempts: attempts}, &AllFailedError{Last: last}
}

func (r *Router) emitBreaker(t Target, b *Breaker) {
	if r.Hooks.Breaker != nil {
		r.Hooks.Breaker(t.Provider.Name(), b.State())
	}
}

// backoff is "full jitter" (AWS Architecture Blog): uniform in [0, min(max, base*2^i)].
func (r *Router) backoff(i int) time.Duration {
	d := r.BaseBackoff << i
	if d <= 0 || d > r.MaxBackoff {
		d = r.MaxBackoff
	}
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d) + 1))
}

func sleep(ctx context.Context, d time.Duration) error {
	if d == 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Chat is a convenience wrapper for non-streaming calls.
func (r *Router) Chat(ctx context.Context, targets []Target, req *api.ChatRequest) (*api.ChatResponse, Result, error) {
	var out *api.ChatResponse
	res, err := r.Do(ctx, targets, func(ctx context.Context, t Target) error {
		resp, err := t.Provider.Chat(ctx, t.Model, req)
		out = resp
		return err
	})
	return out, res, err
}
