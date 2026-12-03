# 0002. Ordered fallback, full-jitter retries and a per-provider circuit breaker

- Status: Accepted
- Date: 2026-12-03

## Context
LLM providers fail in correlated ways: regional overloads (HTTP 529/503), rate limits (429) and slow degradations that last minutes. A naive retry loop makes these worse: every client retries at once, amplifying load on a provider that is already struggling (retry storm), while users wait through timeouts that were predictable.

## Options
1. **Retry the same provider N times.** Simple; useless during a provider-wide outage.
2. **Load-balance across providers** (round-robin or weighted). Spreads load, but different models give different answers, so a route becomes non-deterministic in quality.
3. **Ordered fallback**: an alias is a priority list of `(provider, model)` targets. Retry each a bounded number of times, then move to the next.

## Decision
Option 3, with three guards:

- **Retry only what can succeed.** 429, 408, 5xx and transport errors are retryable. Other 4xx return immediately to the client, because the next provider would reject the same malformed request.
- **Full-jitter exponential backoff** (`sleep = rand(0, min(cap, base * 2^attempt))`), from the AWS Architecture Blog analysis, which spreads synchronized retries better than equal or decorrelated jitter at similar cost.
- **A circuit breaker per provider**: after `threshold` consecutive failures, the provider is skipped for `cooldown`; then one probe is allowed (half-open). Its result closes or re-opens the circuit. 4xx responses do not count as failures, so one client sending bad requests cannot take a provider out of rotation for everyone.

## Consequences
- During an outage, requests skip the failing provider in microseconds instead of waiting for timeouts (see the dashboard's circuit-state panel in the demo).
- Quality per alias is predictable: the fallback order is an explicit product decision in config.
- The breaker is per process. With N replicas, each discovers an outage independently, which costs at most `threshold` failed calls per replica. Acceptable; sharing breaker state would add a network hop to every request.
- Breakers are per provider, not per model. A model-specific outage on a healthy provider is handled by retries and fallback, not by the breaker.
