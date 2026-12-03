# 0001. Go, and the OpenAI Chat Completions API as the only client surface

- Status: Accepted
- Date: 2026-12-03

## Context
A gateway sits on the hot path of every LLM call. It must add little latency, hold thousands of open streams, and be trivial for application teams to adopt. Teams already use OpenAI-compatible SDKs in every language, and most inference servers (vLLM, Ollama, Groq, Together) speak the same API.

## Options
1. **Python (FastAPI)**, the language of most LLM tooling. Fast to write; the GIL and per-request overhead make high-concurrency streaming more expensive, and deployment carries an interpreter.
2. **TypeScript (Node/Bun)**, good streaming ergonomics; one event loop per process.
3. **Go**: goroutines map naturally to one-stream-per-request, `net/http` streams with `http.Flusher`, a single static binary ships in a distroless image.

For the client surface: expose each provider's native API, define a new API, or adopt OpenAI Chat Completions.

## Decision
Go, with the standard library for HTTP, logging (`log/slog`) and JSON. Two dependencies only: `yaml.v3` and the Prometheus client.

Clients speak OpenAI Chat Completions. Providers with other APIs (Anthropic Messages) are translated inside their adapter, so routing, retries, caching and accounting are written once against one shape.

## Consequences
- Adopting the gateway is a base-URL change in an existing SDK.
- Measured overhead is sub-millisecond at p50 (see README, Benchmarks).
- **Out of scope for v1:** multimodal content parts, tool calls and the Responses API. `Message.Content` is a string. Adding content parts means changing `api.Message` to accept the array form and teaching each adapter to translate it; the router and cache do not change.
- Provider-specific features that do not map to the OpenAI shape (Anthropic prompt caching controls, extended thinking) are not exposed. Callers who need them can use `provider/model` passthrough to a dedicated route, or call the provider directly.
