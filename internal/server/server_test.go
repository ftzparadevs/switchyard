package server

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ftzparadevs/switchyard/internal/api"
	"github.com/ftzparadevs/switchyard/internal/config"
)

const testConfig = `
providers:
  - {name: primary, type: mock, fail_status: 503}
  - {name: backup, type: mock}
routes:
  fast: [{target: primary/m1}, {target: backup/m2}]
keys:
  - {name: team-a, key: sk-test-aaaaaaaaaaaaaaaa, rpm: 1000}
  - {name: tiny, key: sk-test-bbbbbbbbbbbbbbbb, rpm: 1}
  - {name: broke, key: sk-test-cccccccccccccccc, budget_usd: 0.000001}
pricing:
  m2: {input: 1000, output: 1000}
retry: {max_attempts: 1, base_backoff: 1ms, max_backoff: 1ms}
`

func newTest(t *testing.T) *httptest.Server {
	cfg, err := config.Parse([]byte(testConfig))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, ts *httptest.Server, key, body string) *http.Response {
	req, _ := http.NewRequest("POST", ts.URL+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

const body = `{"model":"fast","temperature":0,"messages":[{"role":"user","content":"ping"}]}`

func TestAuth(t *testing.T) {
	ts := newTest(t)
	if r := post(t, ts, "sk-wrong-xxxxxxxxxxxx", body); r.StatusCode != 401 {
		t.Fatalf("want 401, got %d", r.StatusCode)
	}
}

func TestFallbackThenCache(t *testing.T) {
	ts := newTest(t)
	r := post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", body)
	if r.StatusCode != 200 || r.Header.Get("X-Switchyard-Target") != "backup/m2" {
		t.Fatalf("want 200 from backup, got %d %q", r.StatusCode, r.Header.Get("X-Switchyard-Target"))
	}
	var out api.ChatResponse
	json.NewDecoder(r.Body).Decode(&out)
	if !strings.Contains(out.Choices[0].Message.Content, "ping") {
		t.Fatalf("unexpected content %q", out.Choices[0].Message.Content)
	}
	if r2 := post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", body); r2.Header.Get("X-Switchyard-Cache") != "hit" {
		t.Fatal("second identical temperature-0 request should be a cache hit")
	}
}

func TestRateLimit(t *testing.T) {
	ts := newTest(t)
	post(t, ts, "sk-test-bbbbbbbbbbbbbbbb", body)
	r := post(t, ts, "sk-test-bbbbbbbbbbbbbbbb", body)
	if r.StatusCode != 429 || r.Header.Get("Retry-After") == "" {
		t.Fatalf("want 429 with Retry-After, got %d", r.StatusCode)
	}
}

func TestBudget(t *testing.T) {
	ts := newTest(t)
	nocache := `{"model":"fast","messages":[{"role":"user","content":"ping"}]}`
	if r := post(t, ts, "sk-test-cccccccccccccccc", nocache); r.StatusCode != 200 {
		t.Fatalf("first call is within budget, got %d", r.StatusCode)
	}
	if r := post(t, ts, "sk-test-cccccccccccccccc", nocache); r.StatusCode != 402 {
		t.Fatalf("second call exceeds the budget, want 402, got %d", r.StatusCode)
	}
}

func TestUnknownModelAndBadBody(t *testing.T) {
	ts := newTest(t)
	if r := post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", `{"model":"nope","messages":[{"role":"user","content":"x"}]}`); r.StatusCode != 404 {
		t.Fatalf("want 404, got %d", r.StatusCode)
	}
	if r := post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", `{not json`); r.StatusCode != 400 {
		t.Fatalf("want 400, got %d", r.StatusCode)
	}
}

func TestStreamFallsBackBeforeFirstByte(t *testing.T) {
	ts := newTest(t)
	r := post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", `{"model":"fast","stream":true,"messages":[{"role":"user","content":"hello world"}]}`)
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("want SSE 200, got %d %s", r.StatusCode, r.Header.Get("Content-Type"))
	}
	var text strings.Builder
	done := false
	sc := bufio.NewScanner(r.Body)
	for sc.Scan() {
		line := strings.TrimPrefix(sc.Text(), "data: ")
		if line == "[DONE]" {
			done = true
			break
		}
		var c api.Chunk
		if json.Unmarshal([]byte(line), &c) == nil && len(c.Choices) > 0 {
			text.WriteString(c.Choices[0].Delta.Content)
		}
	}
	if !done || !strings.Contains(text.String(), "[backup] echo: hello world") {
		t.Fatalf("stream incomplete: done=%v text=%q", done, text.String())
	}
}

func TestMetricsExposed(t *testing.T) {
	ts := newTest(t)
	post(t, ts, "sk-test-aaaaaaaaaaaaaaaa", body)
	r, _ := http.Get(ts.URL + "/metrics")
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	for _, want := range []string{"switchyard_requests_total", "switchyard_fallbacks_total", `switchyard_upstream_attempts_total{outcome="503",provider="primary"}`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("metrics missing %s", want)
		}
	}
}
