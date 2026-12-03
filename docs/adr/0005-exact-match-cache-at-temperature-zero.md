# 0005. Exact-match cache, only for temperature 0

- Status: Accepted
- Date: 2026-12-03

## Context
Repeated prompts are common in production (classification, extraction, evals, retries from clients). Serving them from cache cuts cost and latency to near zero. The risk is serving an answer that is wrong for the request.

## Options
1. **Semantic cache**: embed the prompt, return the cached answer of the nearest neighbor above a similarity threshold. Higher hit ratio, but adds an embedding call to every request, and a near-match can be a different question ("refund policy for EU" vs "for US"). Getting the threshold wrong returns confident wrong answers.
2. **Exact-match cache** on a hash of everything that affects the output.
3. **No cache.**

## Decision
Option 2, and only when the request sets `temperature: 0`. A request with sampling asked for variety; returning a cached reply would silently remove it. Streams are not cached.

The key is SHA-256 over the normalized request: the alias, messages, and every sampling parameter; `stream` and `user` are excluded because they do not change the content. Storage is an LRU with TTL (`container/list` + map, O(1) both ways).

## Consequences
- Zero false positives by construction.
- Hits are marked with `X-Switchyard-Cache: hit` and counted in `switchyard_cache_hits_total` / `_misses_total`, so the hit ratio is measured before anyone argues for a semantic cache.
- A cache hit does not count toward the key's spend, which is correct (no provider cost).
- Semantic caching stays a candidate, to be decided with data: if measured exact-match hit ratio is low but logged prompts show many near-duplicates, run an offline evaluation of thresholds against labeled pairs before enabling it.
