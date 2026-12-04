# Rate limit Visits per Client with a fixed Window

Requests to follow a Code (`GET /{code}`) are limited to 60 per Client per Window. A Client is the direct connection IP. Each Client's one-minute Window starts at that Client's first request. Creating Links, reading Link details and `/health` are not limited. The counters live in process memory alongside the Links (ADR 0001), and at most 10,000 Clients are tracked at a time.

## Considered options

- **One global limit, not per Client.** This is simpler and uses constant memory. However, one noisy Client would use up the budget and every other Client's Visits would be refused. Per-Client limiting confines the cost to the Client causing it, and the price is state that grows with the number of Clients. The cap below bounds that state.
- **Fixed Window, not a token bucket or sliding log.** A fixed Window is one counter and one start time per Client, it is easy to explain, and `Retry-After` follows directly from it (the time until the Window ends). The known weakness is the boundary: a Client can make 60 requests at the end of one Window and 60 more at the start of the next, so up to 120 can arrive in a short burst. We accept that for this service. Because each Window starts at the Client's own first request rather than on the wall-clock minute, Clients don't all reset at the same moment. A sliding log would be exact but stores every request time. A token bucket smooths bursts but is harder to explain and to express as a single `Retry-After`.
- **Direct IP, not forwarded headers.** `X-Forwarded-For` and similar headers can be forged by anyone unless a trusted proxy sets them. Trusting them would let any Client get a fresh budget on every request. Clients behind a shared NAT or proxy therefore share one limit.

## Consequences

- Requests over the limit get `429` with `{"error": ...}` and `Retry-After`, and are not Visits.
- A Client's entry expires when its Window ends. When 10,000 Clients are tracked and a new one arrives, expired entries are evicted first. If none have expired, the new Client is refused with `429`. A live counter is never dropped, because dropping one would hand an over-limit Client a fresh budget. The trade-off is that a flood of distinct addresses can lock out new Clients for up to one Window.
- Counters reset when the process restarts and are not shared between instances. No distributed storage is used.
