# Architecture Decision Records

Each record captures one decision: the context, the options weighed, what was chosen and what it costs. Format after [Michael Nygard](https://cognitect.com/blog/2011/11/15/documenting-architecture-decisions).

| # | Decision | Status |
|---|---|---|
| [0001](0001-go-and-openai-compatible-surface.md) | Go, and the OpenAI Chat Completions API as the only client surface | Accepted |
| [0002](0002-ordered-fallback-retry-and-circuit-breaker.md) | Ordered fallback, full-jitter retries and a per-provider circuit breaker | Accepted |
| [0003](0003-streaming-fallback-only-before-first-byte.md) | Streams may fall back only before the first byte | Accepted |
| [0004](0004-in-process-state-first.md) | Rate limits, budgets and cache live in process for v1 | Accepted |
| [0005](0005-exact-match-cache-at-temperature-zero.md) | Exact-match cache, only for temperature 0 | Accepted |
| [0006](0006-bounded-metric-cardinality.md) | Prometheus metrics with labels drawn only from config | Accepted |
