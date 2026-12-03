package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ftzparadevs/switchyard/internal/api"
)

func TestToAnthropicMergesAndHoistsSystem(t *testing.T) {
	r := &api.ChatRequest{Messages: []api.Message{
		{Role: "system", Content: "be brief"},
		{Role: "user", Content: "a"},
		{Role: "user", Content: "b"},
		{Role: "assistant", Content: "c"},
	}}
	out := toAnthropic("m", r, 512, false)
	if out.System != "be brief" || len(out.Messages) != 2 || out.Messages[0].Content != "a\n\nb" || out.MaxTokens != 512 {
		t.Fatalf("unexpected translation: %+v", out)
	}
}

func TestAnthropicChatAndStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") == "" {
			w.WriteHeader(401)
			return
		}
		var body anthropicRequest
		json.NewDecoder(r.Body).Decode(&body)
		if !body.Stream {
			fmt.Fprint(w, `{"id":"msg_1","content":[{"type":"text","text":"hello"}],"stop_reason":"max_tokens","usage":{"input_tokens":3,"output_tokens":1}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range []string{
			`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_2","usage":{"input_tokens":3}}}`,
			`event: ping` + "\n" + `data: {"type":"ping"}`,
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hel"}}`,
			`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"lo"}}`,
			`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
		} {
			fmt.Fprint(w, ev+"\n\n")
		}
	}))
	defer srv.Close()
	p := &Anthropic{ProviderName: "anthropic", BaseURL: srv.URL, APIKey: "k", DefaultMaxTokens: 100, Client: srv.Client()}
	r := &api.ChatRequest{Messages: []api.Message{{Role: "user", Content: "hi"}}}

	resp, err := p.Chat(context.Background(), "m", r)
	if err != nil || resp.Choices[0].Message.Content != "hello" || resp.Choices[0].FinishReason != "length" || resp.Usage.TotalTokens != 4 {
		t.Fatalf("chat: %+v %v", resp, err)
	}

	var text strings.Builder
	var last api.Chunk
	err = p.Stream(context.Background(), "m", r, func(c api.Chunk) error {
		text.WriteString(c.Choices[0].Delta.Content)
		last = c
		return nil
	})
	if err != nil || text.String() != "hello" || *last.Choices[0].FinishReason != "stop" || last.Usage.TotalTokens != 5 {
		t.Fatalf("stream: text=%q last=%+v err=%v", text.String(), last, err)
	}

	p.APIKey = "wrong"
	_, err = p.Chat(context.Background(), "m", r)
	if Retryable(err) {
		t.Fatal("401 must not be retried")
	}
}
