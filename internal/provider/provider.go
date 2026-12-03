// Package provider adapts upstream LLM APIs to the gateway's OpenAI-shaped types.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ftzparadevs/switchyard/internal/api"
)

// Provider is one upstream LLM API.
type Provider interface {
	Name() string
	Chat(ctx context.Context, model string, req *api.ChatRequest) (*api.ChatResponse, error)
	// Stream sends deltas to emit. The first call to emit marks the point of no return:
	// after it, the router can no longer fall back to another target (see ADR 0003).
	Stream(ctx context.Context, model string, req *api.ChatRequest, emit func(api.Chunk) error) error
}

// UpstreamError is a non-2xx answer from a provider.
type UpstreamError struct {
	Provider string
	Status   int
	Body     string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("%s: upstream status %d: %s", e.Provider, e.Status, e.Body)
}

// Retryable reports whether trying again (here or on another target) can succeed.
// Rate limits, timeouts, server errors and network failures can; bad requests cannot.
func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return ue.Status == http.StatusTooManyRequests || ue.Status == http.StatusRequestTimeout || ue.Status >= 500
	}
	return true // transport errors, deadline exceeded, malformed upstream bodies
}

// ErrStreamStarted wraps a failure that happened after bytes reached the client.
var ErrStreamStarted = errors.New("stream already started")
