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

func TestOpenAIChatStreamAndErrors(t *testing.T) {
	var sawUsageOpt bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(429)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "gpt-x" {
			t.Errorf("upstream model not rewritten: %v", body["model"])
		}
		if body["stream"] != true {
			fmt.Fprint(w, `{"id":"c1","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
			return
		}
		_, sawUsageOpt = body["stream_options"]
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"h\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"i\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &OpenAI{ProviderName: "openai", BaseURL: srv.URL, APIKey: "k", Client: srv.Client()}
	r := &api.ChatRequest{Model: "alias", Messages: []api.Message{{Role: "user", Content: "x"}}}

	resp, err := p.Chat(context.Background(), "gpt-x", r)
	if err != nil || resp.Choices[0].Message.Content != "hi" || resp.Usage.TotalTokens != 2 {
		t.Fatalf("chat: %+v %v", resp, err)
	}
	var sb strings.Builder
	if err := p.Stream(context.Background(), "gpt-x", r, func(c api.Chunk) error {
		sb.WriteString(c.Choices[0].Delta.Content)
		return nil
	}); err != nil || sb.String() != "hi" || !sawUsageOpt {
		t.Fatalf("stream: %q usageOpt=%v err=%v", sb.String(), sawUsageOpt, err)
	}
	p.APIKey = "bad"
	if _, err := p.Chat(context.Background(), "gpt-x", r); !Retryable(err) {
		t.Fatal("429 must be retryable")
	}
	if r.Model != "alias" {
		t.Fatal("provider must not mutate the caller's request")
	}
}
