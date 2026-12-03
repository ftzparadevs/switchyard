# 0004. Rate limits, budgets and cache live in process for v1

- Status: Accepted
- Date: 2026-12-03

## Context
Rate limits, spend budgets and the response cache all need state. With one replica, memory is enough. With several, each replica sees only its share of traffic.

## Options
1. **Redis from day one.** Correct across replicas; adds a dependency, a network hop on every request, and a failure mode (what happens when Redis is down?).
2. **In-process state, documented ceiling, clear upgrade path.**

## Decision
Option 2 for v1. Each mechanism is a small type behind a narrow method (`Limiter.Allow`, `LRU.Get/Put`, `Server.account`), so moving it to Redis changes one file.

## Consequences
- **Rate limits** are per replica: with N replicas a key can reach N times its `rpm`. Upgrade: a token bucket in Redis as one Lua script (atomic read-refill-take), or a sliding-window counter.
- **Budgets** reset on restart and are per replica. Upgrade: `INCRBYFLOAT` on a per-key, per-period Redis key, with periodic persistence to Postgres for billing.
- **Cache** is per replica, so the hit ratio falls as replicas grow. Upgrade: Redis with TTL; keep the in-process LRU as an L1 in front.
- Decision trigger: the first deployment with more than one replica, or the first budget that must survive a deploy.
- Fail-open vs fail-closed for Redis will need its own ADR then: for rate limits, fail-open (serve traffic) is usually right; for hard budgets, fail-closed.
