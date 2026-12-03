package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/ftzparadevs/switchyard/internal/api"
)

// OpenAI speaks the Chat Completions API. Any OpenAI-compatible server works
// (vLLM, Ollama, Groq, Together...) by changing BaseURL.
type OpenAI struct {
	ProviderName string
	BaseURL      string // e.g. https://api.openai.com/v1
	APIKey       string
	Client       *http.Client
}

func (p *OpenAI) Name() string { return p.ProviderName }

func (p *OpenAI) post(ctx context.Context, model string, req *api.ChatRequest, stream bool) (*http.Response, error) {
	body := *req
	body.Model = model
	body.Stream = stream
	payload := map[string]any{}
	raw, _ := json.Marshal(body)
	_ = json.Unmarshal(raw, &payload)
	if stream {
		payload["stream_options"] = map[string]bool{"include_usage": true}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := p.Client.Do(hreq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &UpstreamError{Provider: p.ProviderName, Status: resp.StatusCode, Body: string(b)}
	}
	return resp, nil
}

func (p *OpenAI) Chat(ctx context.Context, model string, req *api.ChatRequest) (*api.ChatResponse, error) {
	resp, err := p.post(ctx, model, req, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out api.ChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: decode response: %w", p.ProviderName, err)
	}
	return &out, nil
}

func (p *OpenAI) Stream(ctx context.Context, model string, req *api.ChatRequest, emit func(api.Chunk) error) error {
	resp, err := p.post(ctx, model, req, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return readSSE(resp.Body, func(_, data string) error {
		if data == "[DONE]" {
			return nil
		}
		var c api.Chunk
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			return fmt.Errorf("%s: decode chunk: %w", p.ProviderName, err)
		}
		return emit(c)
	})
}
