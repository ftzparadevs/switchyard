<div align="center">

# switchyard

**A fast, observable LLM gateway in Go.**
One OpenAI-compatible endpoint in front of Anthropic, OpenAI and any OpenAI-compatible server,
with fallback, circuit breakers, per-team keys, rate limits, budgets and cost metrics.

[![ci](https://github.com/ftzparadevs/switchyard/actions/workflows/ci.yml/badge.svg)](https://github.com/ftzparadevs/switchyard/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go)
![deps](https://img.shields.io/badge/dependencies-2-brightgreen)
[![license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

</div>

```
p50 0.54 ms gateway overhead · 60k req/s on a laptop · 2 dependencies · 1 static binary
```

---

## Why

Every team that ships LLM features ends up rebuilding the same plumbing: retry when the provider is overloaded, switch providers during an outage, stop one team's batch job from burning the monthly budget, and answer "how much did we spend, and on what?". switchyard puts that plumbing in one place, in front of all your providers, so application code just calls `/v1/chat/completions`.

## Quick start (no API keys needed)

```bash
git clone https://github.com/ftzparadevs/switchyard && cd switchyard
make demo      # gateway + Prometheus + Grafana, provisioned
make traffic   # in another terminal: mixed traffic, including a provider that always fails
```

Open **http://localhost:3000**. The demo routes `smart` to a provider that returns 503 on every call and falls back to a healthy one, so you can watch retries, fallback and the circuit breaker open in real time.

```bash
curl -s localhost:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-sy-demo-0000000000000000" \
  -d '{"model":"smart","messages":[{"role":"user","content":"hello"}]}' -D - 
# X-Switchyard-Target: steady/model-b     <- who actually answered
# X-Switchyard-Attempts: 1                <- breaker is open, the failing provider is skipped
```

## Use it from your code

It is a drop-in base URL for any OpenAI SDK:

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="sk-sy-your-virtual-key")
resp = client.chat.completions.create(
    model="smart",  # an alias from config.yaml, or "provider/model"
    messages=[{"role": "user", "content": "Summarize this ticket in one line."}],
    stream=True,
)
for chunk in resp:
    print(chunk.choices[0].delta.content or "", end="")
```

## Features

| Feature | What it does |
|---|---|
| **Unified API** | OpenAI Chat Completions in, Anthropic Messages or any OpenAI-compatible server out (OpenAI, vLLM, Ollama, Groq, Together). Streaming included, with Anthropic SSE events translated to OpenAI chunks. |
| **Fallback chains** | An alias is an ordered list of `provider/model` targets. Retryable failures (429, 5xx, network) move down the list; bad requests return immediately. |
| **Retries that do not make outages worse** | Exponential backoff with full jitter, bounded per target. |
| **Circuit breakers** | Per provider: after N consecutive failures, skip it for a cooldown, then probe once. Client errors never trip it. |
| **Safe streaming fallback** | Streams can fail over until the first byte; after that the client gets a clean SSE error instead of a spliced answer. |
| **Virtual keys** | Teams get revocable gateway keys; provider keys never leave the server. Per-key model allow-lists. |
| **Rate limits and budgets** | Token bucket per key (`429` + `Retry-After`); spend cap per key in USD (`402`). |
| **Response cache** | Exact-match LRU with TTL, only for `temperature: 0`, so it never removes randomness a caller asked for. |
| **Observability** | Prometheus metrics for latency, time to first token, tokens, cost, fallbacks, circuit state and cache hit ratio. Grafana dashboard included. JSON logs with request IDs. |
| **Production basics** | Graceful drain on SIGTERM, body size cap, slowloris guard, distroless non-root image, signed releases with SBOM. |

## Architecture

```mermaid
flowchart LR
    subgraph Clients
        A[Service A<br/>OpenAI SDK]
        B[Service B<br/>curl / any language]
    end
    subgraph switchyard
        direction TB
        H[HTTP + auth<br/>virtual keys] --> L[rate limit<br/>+ budget]
        L --> C{cache<br/>temp 0?}
        C -- miss --> R[router<br/>fallback + retries]
        R --> CB[circuit breakers]
        CB --> AD[provider adapters]
        M[(Prometheus<br/>metrics)]
    end
    A & B --> H
    AD --> P1[Anthropic]
    AD --> P2[OpenAI]
    AD --> P3[vLLM / Ollama]
    M -.-> G[Grafana]
```

The request path, the failure-handling table and security notes are in **[docs/architecture.md](docs/architecture.md)**.

## Design decisions

Every non-obvious choice is written down as an Architecture Decision Record, with the options that lost and what the choice costs:

- [0001](docs/adr/0001-go-and-openai-compatible-surface.md) Go, and the OpenAI API as the only client surface
- [0002](docs/adr/0002-ordered-fallback-retry-and-circuit-breaker.md) Ordered fallback, full-jitter retries, per-provider circuit breaker
- [0003](docs/adr/0003-streaming-fallback-only-before-first-byte.md) Streams fall back only before the first byte
- [0004](docs/adr/0004-in-process-state-first.md) In-process state for v1, and the exact trigger to move it to Redis
- [0005](docs/adr/0005-exact-match-cache-at-temperature-zero.md) Exact-match cache over semantic cache
- [0006](docs/adr/0006-bounded-metric-cardinality.md) Metric labels only from config, never from requests

## Observability

![Grafana dashboard](docs/img/dashboard.png)

| Metric | What it answers |
|---|---|
| `switchyard_request_duration_seconds` | Is the gateway fast? (p50/p99 by alias, stream vs not) |
| `switchyard_time_to_first_token_seconds` | How fast does a streamed answer start? |
| `switchyard_upstream_attempts_total{provider,outcome}` | Which provider is failing, and how? |
| `switchyard_fallbacks_total{from,to}` | How often are we serving from the backup? |
| `switchyard_circuit_state{provider}` | Is a provider currently taken out of rotation? |
| `switchyard_tokens_total`, `switchyard_cost_usd_total` | Who is spending what? |
| `switchyard_cache_hits_total` / `_misses_total` | Is the cache worth it? |

## Benchmarks

Gateway overhead, measured with the included closed-loop load generator against a zero-latency mock provider, so the numbers are the gateway's own cost (auth, rate limit, routing, accounting, JSON in and out, one log line per request).

| Concurrency | Throughput | p50 | p90 | p99 |
|---|---|---|---|---|
| 50 | 60,539 req/s | 0.54 ms | 1.90 ms | 3.44 ms |
| 200 | 67,102 req/s | 1.63 ms | 7.65 ms | 15.43 ms |

Intel i5-11400H (6 cores / 12 threads), load generator on the same machine, 10 s per run, 0 errors. Reproduce with `make bench`. For context, a typical LLM call takes 300 ms to tens of seconds, so the gateway adds well under 1% at the median.

## Configuration

```yaml
providers:
  - { name: anthropic, type: anthropic, base_url: https://api.anthropic.com/v1, api_key: ${ANTHROPIC_API_KEY} }
  - { name: openai,    type: openai,    base_url: https://api.openai.com/v1,    api_key: ${OPENAI_API_KEY} }

routes:
  smart:
    - target: anthropic/claude-sonnet-5-5
    - target: openai/gpt-5

keys:
  - { name: search-team, key: ${SWITCHYARD_KEY_SEARCH}, rpm: 600, budget_usd: 50, models: [smart] }
```

`${VARS}` are expanded from the environment, so secrets stay out of the file. Unknown fields are rejected at startup. The full reference is [config.example.yaml](config.example.yaml).

## Development

```bash
make test    # unit + integration tests with -race
make bench   # overhead benchmark
make build   # static binaries in ./bin
```

CI runs vet, race-enabled tests, `govulncheck`, and a Trivy scan of the image that fails on HIGH/CRITICAL. Tagged releases push to GHCR with an SBOM and build provenance, signed keyless with Sigstore cosign.

```
cmd/switchyard     entrypoint, graceful shutdown
cmd/loadtest       load generator used for the benchmarks
internal/api       OpenAI wire types
internal/provider  adapters: openai-compatible, anthropic, mock
internal/router    fallback, retries, circuit breaker
internal/ratelimit token buckets
internal/cache     LRU + TTL
internal/metrics   Prometheus series
internal/server    HTTP, auth, streaming relay, accounting
deploy/            docker compose, Prometheus, Grafana dashboard
docs/              architecture and ADRs
```

## Roadmap

- [ ] OpenTelemetry traces, one span per upstream attempt
- [ ] Redis-backed limits, budgets and cache for multi-replica deployments ([ADR 0004](docs/adr/0004-in-process-state-first.md))
- [ ] Tool calls and multimodal content parts
- [ ] Helm chart and Kubernetes manifests with HPA on in-flight streams
- [ ] Latency-aware routing (pick the healthiest target, not only the first)

## Prior art

switchyard is a from-scratch implementation written to study and demonstrate how production LLM gateways work. The design was informed by reading these projects, which are far more complete and are what you should run in production today:

- [LiteLLM](https://github.com/BerriAI/litellm): the reference for provider coverage and the virtual-key model
- [Bifrost](https://github.com/maximhq/bifrost): a high-performance Go gateway
- [Portkey AI Gateway](https://github.com/Portkey-AI/gateway): routing configs and fallbacks

## License

[MIT](LICENSE)
