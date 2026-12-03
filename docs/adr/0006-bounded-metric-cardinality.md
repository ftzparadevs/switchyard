# 0006. Prometheus metrics with labels drawn only from config

- Status: Accepted
- Date: 2026-12-03

## Context
A gateway is the best place to observe LLM usage: latency, errors, tokens and spend per team. Prometheus is the default in Kubernetes environments. Its main failure mode is label cardinality: each unique label combination is a separate time series held in memory.

## Decision
Every label value comes from configuration, never from request input:
- `alias` is a configured route name. Direct `provider/model` calls are recorded as `direct`, and unknown models as `invalid`, so a client cannot create series by sending random model names.
- `key` is the configured key **name**, never the secret.
- `provider`, `from`, `to` come from config; `code`/`outcome` are HTTP status codes.

Metrics cover the four golden signals plus LLM-specific ones: time to first token, tokens by direction, estimated cost, cache hit ratio, fallbacks and circuit state. A provisioned Grafana dashboard ships in `deploy/`.

## Consequences
- Series count is bounded by `aliases x keys x status codes` and does not grow with traffic.
- Per-user or per-request analysis (which prompt was slow?) does not belong in metrics. That is the job of logs (structured JSON with request IDs) and, later, traces. OpenTelemetry tracing is the next observability step, with spans per upstream attempt.
- Cost is an estimate from the configured price table; the provider invoice remains the source of truth.
