# Architecture

## Request path

```mermaid
sequenceDiagram
    autonumber
    participant C as Client (any OpenAI SDK)
    participant G as switchyard
    participant P1 as Provider A
    participant P2 as Provider B
    C->>G: POST /v1/chat/completions (virtual key)
    G->>G: auth (SHA-256 lookup), model allow-list
    G->>G: rate limit (token bucket), budget check
    G->>G: cache lookup (temperature 0 only)
    G->>P1: attempt 1
    P1-->>G: 503
    G->>G: full-jitter backoff, breaker.Record(fail)
    G->>P1: attempt 2
    P1-->>G: 503 (breaker opens at threshold)
    G->>P2: fallback
    P2-->>G: 200 + usage
    G->>G: tokens + cost accounting, cache put
    G-->>C: 200 + X-Switchyard-Target: B/model
```

## Components

| Package | Responsibility |
|---|---|
| `internal/api` | OpenAI-compatible wire types |
| `internal/provider` | One adapter per upstream API (OpenAI-compatible, Anthropic Messages, mock); error classification (`Retryable`) |
| `internal/router` | Alias resolution, ordered fallback, retries with full jitter, circuit breakers |
| `internal/ratelimit` | Per-key token buckets |
| `internal/cache` | Exact-match LRU with TTL |
| `internal/metrics` | Prometheus series with bounded labels |
| `internal/server` | HTTP handlers, auth, streaming relay, accounting, error mapping |
| `cmd/switchyard` | Config loading, graceful shutdown |
| `cmd/loadtest` | Closed-loop load generator used for the benchmarks |

## Failure handling

| Failure | Behavior | Client sees |
|---|---|---|
| Provider 429 / 5xx / network error | Retry with backoff, then next target | 200 from the fallback, or 502 if all fail |
| Provider 4xx (bad request, auth) | Stop immediately, breaker untouched | The upstream status and message |
| Provider down for minutes | Breaker opens, target skipped instantly | 200 from the fallback, no added latency |
| Failure after the first streamed byte | Terminal (ADR 0003) | An SSE error event, no `[DONE]` |
| Upstream slower than `timeouts.upstream` | Context cancelled | 504 |
| Client disconnects | Context cancelled, upstream call aborted | (nobody is listening; logged as 499) |
| Key over `rpm` | Rejected before any upstream call | 429 + `Retry-After` |
| Key over `budget_usd` | Rejected before any upstream call | 402 |
| SIGTERM (rolling deploy) | Stop accepting, drain in-flight streams up to 25 s | Streams finish normally |

## Security notes
- Provider keys never leave the gateway; clients hold revocable virtual keys.
- Keys are looked up by SHA-256 digest; the secret is never a metric label or log field.
- Config refuses to start with no keys, or with keys shorter than 16 characters (catches an unset env var expanding to empty).
- Request bodies are capped at 4 MiB; `ReadHeaderTimeout` guards against slowloris.
- The container is distroless, static and non-root. Releases are signed with Sigstore cosign (keyless) and ship an SBOM.
