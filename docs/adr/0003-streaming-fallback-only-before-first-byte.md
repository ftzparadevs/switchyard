# 0003. Streams may fall back only before the first byte

- Status: Accepted
- Date: 2026-12-03

## Context
Most production LLM traffic is streamed (SSE) for perceived latency. Once the gateway writes the HTTP status and the first chunk to the client, it has committed: it cannot change the status code, and a different model would continue someone else's sentence.

## Options
1. **Buffer the whole upstream stream, then relay.** Makes fallback always possible; destroys time-to-first-token, the reason to stream.
2. **Splice a second provider's stream mid-answer.** Produces incoherent text and double-counted tokens.
3. **Fallback until the first byte, then commit.**

## Decision
Option 3. Status and headers are written lazily on the first chunk. Any failure before it (connection refused, 429, 5xx, an overload error event) goes through normal retry and fallback. A failure after it is wrapped in `ErrStreamStarted`, which the router treats as terminal; the server sends a final SSE event with an OpenAI-shaped error so SDKs surface it, and does not send `[DONE]`.

## Consequences
- Time to first token is the upstream's TTFT plus gateway overhead, and is exported as `switchyard_time_to_first_token_seconds`.
- Most provider failures (auth, rate limits, overload at admission) happen before the first byte, so most failures are still invisible to users.
- Mid-stream failures surface to the client. Clients that need exactly-once answers should retry at the application level.
- `X-Switchyard-Target` tells the caller which provider actually answered, which matters for debugging quality differences.
