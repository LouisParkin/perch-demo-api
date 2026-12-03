# Spec: Add per-Client rate limiting

## Problem Statement

Any Client can follow Codes as fast as it likes. One noisy or abusive Client can inflate a Link's Visit count, try Codes cheaply by brute force, and use up the service's capacity at everyone else's expense. The service has no notion of who is sending requests, so it cannot hold any single Client back.

## Solution

Following a Code (`GET /{code}`, which also covers `HEAD`) is subject to a per-Client **Rate Limit**: at most 60 requests in a fixed one-minute window. The window starts at that Client's first such request. The Client is the direct remote IP address, and forwarding headers are ignored. When a Client goes over the limit, it gets `429 Too Many Requests` with `{"error": "too many requests"}` and a `Retry-After` header. A refused request does not redirect and is not counted as a Visit. Creating Links, reading Link details and the health check stay unrestricted. All state stays in process memory (ADR 0001), and the design is recorded in ADR 0002.

## User Stories

1. As an operator, I want each Client limited to 60 requests per minute when following Codes, so that one Client cannot overwhelm the service.
2. As a Link owner, I want requests refused by the Rate Limit excluded from Visits, so that a flood from one Client cannot inflate my Link's Visit count.
3. As a Client following a Code normally, I want my first 60 requests in a window redirected as usual, so that ordinary use is unaffected.
4. As a Client that has gone over the Rate Limit, I want a `429` with a JSON error, so that my tooling can tell rate limiting apart from other failures.
5. As a Client that has gone over the Rate Limit, I want a `Retry-After` header giving the whole number of seconds left in my window, rounded up, so that I know when to try again.
6. As a Client, I want my window to start at my first request rather than at a clock-minute boundary, so that my budget is predictable.
7. As a Client whose window has passed, I want my next request to start a fresh window with a full budget, so that I am only held back while I am over the limit.
8. As one Client, I want other Clients' traffic to have no effect on my budget, so that a noisy neighbour cannot lock me out (per-Client rather than global, ADR 0002).
9. As an operator, I want each IPv4 and each IPv6 address treated as its own Client, with the port ignored, so that reconnecting from a new port does not reset a Client's budget.
10. As an operator, I want `X-Forwarded-For` and `X-Real-IP` ignored, so that a Client cannot forge a header to get a new budget on every request.
11. As an operator, I want `HEAD /{code}` to count against the Rate Limit even though it is not a Visit, so that link checkers cannot hammer the Visit route without limit.
12. As an operator, I want requests for unknown Codes (404) to count against the Rate Limit, so that guessing Codes is not free.
13. As a Link creator, I want `POST /links` left unrestricted, so that creating Links is unaffected by this feature.
14. As an API consumer, I want `GET /links/{code}` left unrestricted, so that reading Visit counts is never refused.
15. As an operator running liveness probes, I want `GET /health` never rate limited, so that probes never get a 429.
16. As an API consumer, I want unmatched routes (JSON 404/405) to behave as they do today, so that routing errors are unchanged.
17. As an operator, I want memory for Rate Limit tracking capped at 10,000 Clients, so that a flood of distinct addresses cannot exhaust memory.
18. As an operator, I want expired entries evicted first when a new Client arrives and the table is full, so that the cap only bites when there are 10,000 live Clients.
19. As a Client that is already tracked, I want never to be refused because the table is full, so that my live counter is never dropped or reset by other Clients arriving.
20. As a new Client arriving when the table is full and nothing has expired, I want a `429` with the same JSON error and a `Retry-After`, so that I can retry once space frees up.
21. As a developer, I want Rate Limit state guarded by the server's mutex, so that concurrent requests are counted exactly and `go test -race` passes.
22. As a developer, I want no new dependencies, storage or authentication, so that the service keeps to its standard-library, in-memory design.
23. As a developer, I want to test window rollover and expiry without waiting a real minute, so that the test suite stays fast.

## Implementation Decisions

- **Client identity**: the Client is the host part of the request's remote address, with the port removed. If the remote address cannot be split into host and port, the whole value is used as the Client. Forwarding headers are never read.
- **Scope**: the limit applies only inside the Visit route (`GET /{code}`, including `HEAD`), and the check happens before the Link lookup. This means unknown Codes count too. No other route, and none of the unmatched-route handling, calls the limiter.
- **Fixed window per Client**: each tracked Client has a window start time and a count. A request is allowed if the Client is not tracked, or if its window has passed (now ≥ start + 1 minute). In either case a new window starts at now with count 1. A request is also allowed if count < 60, and then the count goes up by one. Otherwise it is refused. Refused requests do not increase the count.
- **Refusal response**: `429` through the existing JSON error writer, with the message `too many requests`. `Retry-After` is the whole number of seconds until that Client's window ends, rounded up, with a minimum of 1. A refused request does not touch the Link: no redirect and no Visit.
- **Capacity**: at most 10,000 Clients are tracked. When a Client that isn't tracked arrives and the table is full, every entry whose window has passed is removed first. If the table is still full, the new Client is refused with 429. Its `Retry-After` is the time until the earliest tracked window ends, rounded up, with a minimum of 1. A tracked Client is never refused because the table is full.
- **Expiry**: an entry expires when its window has passed. Expired entries are dropped lazily, either when that Client returns (its window is replaced) or during the eviction sweep at capacity. No background goroutine is added.
- **Concurrency**: Rate Limit state is part of the `server` struct and guarded by the existing server mutex, as the AGENTS.md shared-state rule requires. The Rate Limit check and the Visit update may share one critical section or use two separate ones, but a refused request must never reach the Visit update.
- **Clock seam**: `NewHandler` gains optional, variadic configuration, so existing `NewHandler()` calls are unchanged. One exported option supplies the clock (a function returning the current time), and it defaults to `time.Now`. The limit (60), window (1 minute) and cap (10,000) are fixed constants and not configurable. `run` and `main` keep calling `NewHandler()` with no options.
- **Domain records**: `GLOSSARY.md` (Client, Rate Limit, and the updated Visit) and ADR 0002 are already written. New names, messages and tests use **Client** and **Rate Limit** and avoid user, caller, visitor, throttle and quota.

## Testing Decisions

- Good tests check only external HTTP behaviour: status, JSON body, `Location`, `Retry-After`, and Visit counts as reported by `GET /links/{code}`. They never inspect the limiter's internals or unexported functions (AGENTS.md).
- Tests set the Client by setting `RemoteAddr` on `httptest.NewRequest` requests. The existing `do` helper needs a variant, or an extra parameter, that takes a remote address.
- Prior art is `internal/shortlinks/handler_test.go`: `createLink`, `do`, `decode`, `TestAHeadRequestIsNotAVisit` and `TestConcurrentVisitsAreAllCounted`. The concurrent test makes 50 Visits from httptest's default Client, which is under the limit, so it stays valid.
- The 10,000-Client cap is tested by sending requests from 10,000 distinct addresses. This is cheap because everything is in memory, so the cap does not need to be configurable.
- `go vet ./...` and `go test -race ./...` must pass. That includes a concurrent test showing that exactly 60 of many simultaneous requests from one Client are redirected.

## Test seams

Everything is tested through one existing seam, the HTTP handler returned by `shortlinks.NewHandler`, driven with `httptest`. Each request's Client is set through `RemoteAddr`. The only new public surface is the optional clock option on `NewHandler`. Every assertion is made on the HTTP response or on the Visit count from `GET /links/{code}`.

### Core HTTP seams

These three are required, and each gets at least one dedicated test.

1. **Each Client has its own limit** (`NewHandler()`, `GET /{code}`):
   - Client A (`192.0.2.1:1234`) makes 60 requests to a Link, and each one gets `302` with `Location` set to the Target. A's 61st request gets `429`.
   - Client B (`198.51.100.7:1234`) then makes 60 requests to the same Link. Each gets `302`, and B's 61st gets `429`. This shows A's usage had no effect on B's budget.
   - After B has used up its budget, A is still refused. This shows B's usage did not reset A's budget either.
   - Variants:
     - The same IP with different ports counts as one Client and shares one budget.
     - Changing `X-Forwarded-For` or `X-Real-IP` between requests from one `RemoteAddr` does not create a new Client.
     - An IPv6 address (`[2001:db8::1]:1234`) is a Client separate from any IPv4 Client.
2. **Retry-After on refusal** (`NewHandler` with an injected clock):
   - A refused request has status `429`, `Content-Type: application/json`, the body `{"error": "too many requests"}`, and a `Retry-After` header holding a whole number of seconds.
   - Its value is the time left in that Client's window, rounded up. For a window that started at T0:
     - a refusal at T0 + 0 s gives `60`
     - a refusal at T0 + 29.8 s gives `31`
     - a refusal at T0 + 59.5 s gives `1`
   - The value depends on when the refused Client's own window started. If Client B started its window 20 s after Client A, then at the same moment B's `Retry-After` is 20 s larger than A's.
   - Once the clock passes T0 + 60 s, the same Client gets `302` again.
   - A new Client refused because the table is full also gets `429` and the same JSON body, with `Retry-After` of at least `1`.
   - Allowed requests (`302`) have no `Retry-After` header.
3. **Refused requests do not add Visits** (`NewHandler()`, observed through `GET /links/{code}`):
   - One Client makes 60 GET requests to a Link, then 10 more. The 10 extra requests all get `429` and include no `Location` header. Afterwards, `GET /links/{code}` reports `visits: 60`.
   - When two Clients each go over the limit on the same Link, Visits equal the total of their allowed GETs (120), not the number of requests sent.
   - A refused `HEAD /{code}` adds no Visit, and an allowed one doesn't either, as before.
   - When many simultaneous requests come from one Client under `-race`, exactly 60 get `302` and the rest get `429`. Visits end at exactly 60.

### Supporting seams

- **`HEAD` and unknown Codes count**: a mix of `HEAD /{code}` and `GET /nope123` requests uses up the budget, and the next `GET /{code}` is refused.
- **Unrestricted routes**: once a Client has used up its budget, `POST /links`, `GET /links/{code}`, `GET /health` and an unmatched route (JSON 404/405) still behave as they do today.
- **`NewHandler` with an injected clock**:
  - Window rollover: after the clock moves past one minute from the Client's first request, the next request redirects and a new 60-request budget starts.
  - The window starts at the first request, not at a clock-minute boundary.
- **Capacity**:
  - With 10,000 live Clients tracked, a new Client gets `429` with `Retry-After`.
  - A tracked Client is still served up to its own limit.
  - After the clock moves past the windows, a new Client is admitted because expired entries are evicted.
- **`run` (existing `cmd/shortlinks` seam)**: the startup test still passes unchanged. No new tests are needed there.

## Out of Scope

- Limiting `POST /links`, `GET /links/{code}`, `/health` or unmatched routes.
- Trusted-proxy support or reading `X-Forwarded-For` / `X-Real-IP`.
- API keys, authentication, or per-key limits.
- Token bucket or sliding-window algorithms (rejected in ADR 0002).
- Distributed or persistent counters, and sharing counters across instances.
- Configuring the limit, window or cap at runtime, or through the environment.
- `X-RateLimit-*` headers or other quota reporting.
- Background cleanup goroutines.

## Further Notes

- Accepted tradeoffs (ADR 0002):
  - A Client can make up to 120 requests in a short period that spans the boundary between two windows.
  - Clients behind a shared NAT share one budget.
  - Counters reset when the process restarts.
- Three details were confirmed at grill approval: `HEAD` counts, unknown Codes count, and a tracked Client is never refused because the table is full.
- This is design only. No code was changed while writing this Spec.
