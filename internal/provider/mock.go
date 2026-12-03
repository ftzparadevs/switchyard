package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
)

// Mock is an in-process provider with configurable latency and failures.
// It powers tests, local demos and the overhead benchmark without spending tokens.
type Mock struct {
	ProviderName string
	Latency      time.Duration
	FailStatus   int // when non-zero, every call fails with this upstream status
}

func (p *Mock) Name() string { return p.ProviderName }

func (p *Mock) reply(req *api.ChatRequest) string {
	last := ""
	if n := len(req.Messages); n > 0 {
		last = req.Messages[n-1].Content
	}
	return fmt.Sprintf("[%s] echo: %s", p.ProviderName, last)
}

func (p *Mock) wait(ctx context.Context) error {
	if p.FailStatus != 0 {
		return &UpstreamError{Provider: p.ProviderName, Status: p.FailStatus, Body: http.StatusText(p.FailStatus)}
	}
	select {
	case <-time.After(p.Latency):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func usageFor(req *api.ChatRequest, out string) api.Usage {
	in := 0
	for _, m := range req.Messages {
		in += len(strings.Fields(m.Content))
	}
	o := len(strings.Fields(out))
	return api.Usage{PromptTokens: in, CompletionTokens: o, TotalTokens: in + o}
}

func (p *Mock) Chat(ctx context.Context, model string, req *api.ChatRequest) (*api.ChatResponse, error) {
	if err := p.wait(ctx); err != nil {
		return nil, err
	}
	out := p.reply(req)
	return &api.ChatResponse{
		ID: "mock-" + fmt.Sprint(time.Now().UnixNano()), Object: "chat.completion",
		Created: time.Now().Unix(), Model: model,
		Choices: []api.Choice{{Message: api.Message{Role: "assistant", Content: out}, FinishReason: "stop"}},
		Usage:   usageFor(req, out),
	}, nil
}

func (p *Mock) Stream(ctx context.Context, model string, req *api.ChatRequest, emit func(api.Chunk) error) error {
	if err := p.wait(ctx); err != nil {
		return err
	}
	out := p.reply(req)
	id := "mock-" + fmt.Sprint(time.Now().UnixNano())
	mk := func(d api.Delta, fr *string) api.Chunk {
		return api.Chunk{ID: id, Object: "chat.completion.chunk", Created: time.Now().Unix(), Model: model,
			Choices: []api.ChunkChoice{{Delta: d, FinishReason: fr}}}
	}
	if err := emit(mk(api.Delta{Role: "assistant"}, nil)); err != nil {
		return err
	}
	for _, w := range strings.SplitAfter(out, " ") {
		if err := emit(mk(api.Delta{Content: w}, nil)); err != nil {
			return err
		}
	}
	stop := "stop"
	last := mk(api.Delta{}, &stop)
	u := usageFor(req, out)
	last.Usage = &u
	return emit(last)
}
