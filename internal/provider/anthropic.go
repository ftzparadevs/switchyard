package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ftzparadevs/switchyard/internal/api"
)

const anthropicVersion = "2023-06-01"

// Anthropic translates OpenAI-shaped requests to the Messages API and back.
type Anthropic struct {
	ProviderName     string
	BaseURL          string // e.g. https://api.anthropic.com/v1
	APIKey           string
	DefaultMaxTokens int
	Client           *http.Client
}

func (p *Anthropic) Name() string { return p.ProviderName }

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicRequest struct {
	Model         string             `json:"model"`
	System        string             `json:"system,omitempty"`
	Messages      []anthropicMessage `json:"messages"`
	MaxTokens     int                `json:"max_tokens"`
	Temperature   *float64           `json:"temperature,omitempty"`
	TopP          *float64           `json:"top_p,omitempty"`
	StopSequences []string           `json:"stop_sequences,omitempty"`
	Stream        bool               `json:"stream,omitempty"`
}

type anthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type anthropicResponse struct {
	ID         string `json:"id"`
	Content    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      anthropicUsage `json:"usage"`
}

// toAnthropic moves system turns into the top-level system field and merges
// consecutive same-role turns, which the Messages API requires to alternate.
func toAnthropic(model string, req *api.ChatRequest, defaultMax int, stream bool) anthropicRequest {
	out := anthropicRequest{
		Model: model, Temperature: req.Temperature, TopP: req.TopP,
		StopSequences: req.Stop, Stream: stream, MaxTokens: defaultMax,
	}
	if req.MaxTokens != nil {
		out.MaxTokens = *req.MaxTokens
	}
	var system []string
	for _, m := range req.Messages {
		if m.Role == "system" || m.Role == "developer" {
			system = append(system, m.Content)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		if n := len(out.Messages); n > 0 && out.Messages[n-1].Role == role {
			out.Messages[n-1].Content += "\n\n" + m.Content
			continue
		}
		out.Messages = append(out.Messages, anthropicMessage{Role: role, Content: m.Content})
	}
	out.System = strings.Join(system, "\n\n")
	return out
}

func finishReason(stop string) string {
	switch stop {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	default: // end_turn, stop_sequence
		return "stop"
	}
}

func (p *Anthropic) post(ctx context.Context, body anthropicRequest) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.BaseURL+"/messages", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("x-api-key", p.APIKey)
	hreq.Header.Set("anthropic-version", anthropicVersion)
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

func (p *Anthropic) Chat(ctx context.Context, model string, req *api.ChatRequest) (*api.ChatResponse, error) {
	resp, err := p.post(ctx, toAnthropic(model, req, p.DefaultMaxTokens, false))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var ar anthropicResponse
	if err := json.NewDecoder(resp.Body).Decode(&ar); err != nil {
		return nil, fmt.Errorf("%s: decode response: %w", p.ProviderName, err)
	}
	var text strings.Builder
	for _, c := range ar.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return &api.ChatResponse{
		ID: ar.ID, Object: "chat.completion", Created: time.Now().Unix(), Model: model,
		Choices: []api.Choice{{
			Message:      api.Message{Role: "assistant", Content: text.String()},
			FinishReason: finishReason(ar.StopReason),
		}},
		Usage: api.Usage{
			PromptTokens: ar.Usage.InputTokens, CompletionTokens: ar.Usage.OutputTokens,
			TotalTokens: ar.Usage.InputTokens + ar.Usage.OutputTokens,
		},
	}, nil
}

// Stream maps Messages API events to OpenAI chunks:
// message_start -> role delta, content_block_delta -> content delta,
// message_delta -> finish_reason + usage, error -> error.
func (p *Anthropic) Stream(ctx context.Context, model string, req *api.ChatRequest, emit func(api.Chunk) error) error {
	resp, err := p.post(ctx, toAnthropic(model, req, p.DefaultMaxTokens, true))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var id string
	var usage api.Usage
	created := time.Now().Unix()
	chunk := func(d api.Delta, finish *string) api.Chunk {
		return api.Chunk{ID: id, Object: "chat.completion.chunk", Created: created, Model: model,
			Choices: []api.ChunkChoice{{Delta: d, FinishReason: finish}}}
	}
	return readSSE(resp.Body, func(event, data string) error {
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				ID    string         `json:"id"`
				Usage anthropicUsage `json:"usage"`
			} `json:"message"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage anthropicUsage `json:"usage"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return fmt.Errorf("%s: decode event %q: %w", p.ProviderName, event, err)
		}
		switch ev.Type {
		case "message_start":
			id = ev.Message.ID
			usage.PromptTokens = ev.Message.Usage.InputTokens
			return emit(chunk(api.Delta{Role: "assistant"}, nil))
		case "content_block_delta":
			if ev.Delta.Type != "text_delta" {
				return nil
			}
			return emit(chunk(api.Delta{Content: ev.Delta.Text}, nil))
		case "message_delta":
			usage.CompletionTokens = ev.Usage.OutputTokens
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
			fr := finishReason(ev.Delta.StopReason)
			c := chunk(api.Delta{}, &fr)
			c.Usage = &usage
			return emit(c)
		case "error":
			// Anthropic reports overload mid-stream as an event, not a status code.
			status := http.StatusBadGateway
			if ev.Error.Type == "overloaded_error" {
				status = 529
			}
			return &UpstreamError{Provider: p.ProviderName, Status: status, Body: ev.Error.Message}
		}
		return nil // ping, content_block_start/stop, message_stop
	})
}
