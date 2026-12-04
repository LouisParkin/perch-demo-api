# Spec: Add per-Client rate limiting

Status: ready-for-agent

Design records: `GLOSSARY.md` (Client, Window, Rate limit), `docs/adr/0002-per-client-fixed-window-rate-limit.md`, ADR 0001 (in-memory store).

## Problem Statement

Anyone can follow Codes (`GET /{code}`) as often as they like. A single Client can hammer the redirect route, inflate a Link's Visit count, and load the service in a way that hurts every other Client. The API has no authentication, so nothing today tells one Client from another or caps how often one of them can follow Codes.

## Solution

Requests to follow a Code are limited to **60 per Client per Window**. A Client is identified by the IP of its direct connection. A Window is one minute and starts at that Client's first request. A request over the Rate limit is refused with `429 Too Many Requests`, a standard JSON error body and a `Retry-After` header. A refused request is never a Visit, and the Link is not looked up. Creating Links, reading Link details and `/health` stay unlimited. Counters live in process memory next to the Links. No more than 10,000 Clients are tracked at once. Expired entries are evicted before a new Client is refused, and a live counter is never dropped.

## User Stories

1. As an operator, I want each Client limited to 60 requests per Window to follow Codes, so that one noisy Client cannot overload the redirect route.
2. As an operator, I want the limit applied per Client rather than globally, so that one Client using up its budget does not lock everyone else out.
3. As a Client following Codes at a normal rate, I want to be redirected as before, so that the Rate limit is invisible to me.
4. As a Client, I want my 60th request in a Window to still be redirected, so that the limit is exactly 60, not 59.
5. As a Client, I want my 61st request in a Window refused with `429`, so that I know clearly that I've hit the Rate limit.
6. As a Client that has been refused, I want a `{"error": "..."}` JSON body, so that the refusal looks like every other API error.
7. As a Client that has been refused, I want a `Retry-After` header with the whole seconds left until my Window ends, rounded up, so that I know when to try again.
8. As a Client that has been refused, I want `Retry-After` to always be at least 1, so that I'm never told to retry immediately while still limited.
9. As a Client, I want my Window to start at my own first request, so that my budget doesn't reset at an arbitrary wall-clock minute.
10. As a Client whose Window has ended, I want my next request to start a fresh Window with a full budget, so that a past burst doesn't keep me limited.
11. As a Link owner, I want refused requests not counted as Visits, so that a Link's Visit count reflects real redirects only.
12. As a Link owner, I want my Link's Target not revealed to a refused Client, so that refused requests do no work at all.
13. As an operator, I want requests for unknown Codes to use up the Client's budget, so that scanning for Codes is limited too.
14. As a Client over the limit, I want `429` even for an unknown Code, so that the response doesn't reveal whether a Code exists.
15. As an operator, I want `HEAD` requests to `/{code}` to use up the budget, so that link checkers can't bypass the limit, even though they are not Visits.
16. As a Link creator, I want `POST /links` left unlimited, so that the Rate limit doesn't change how I create Links.
17. As a Link owner, I want `GET /links/{code}` left unlimited, so that I can always read my Link's details.
18. As an operator, I want `GET /health` left unlimited, so that health checks never fail because of the Rate limit.
19. As an operator, I want requests to Link details or creation not to use up a Client's budget for following Codes, so that the routes stay independent.
20. As an operator, I want `X-Forwarded-For`, `X-Real-IP` and similar headers ignored, so that a Client can't forge an address to get a fresh budget.
21. As an operator, I want a Client's port ignored, so that opening new connections doesn't give a Client a fresh budget.
22. As an operator, I want each distinct IPv6 address treated as its own Client, so that the rule is simple and predictable. Prefix grouping is a separate decision.
23. As an operator, I want two different IPs to have independent budgets, so that one Client's usage never affects another's.
24. As an operator, I want a Client's entry to expire when its Window ends, so that memory doesn't grow with every Client ever seen.
25. As an operator, I want no more than 10,000 Clients tracked at once, so that a flood of distinct addresses can't exhaust memory.
26. As a new Client arriving while 10,000 Clients are tracked, I want expired entries evicted first to make room, so that I'm only refused when necessary.
27. As an operator, I want a new Client refused with `429` when the cap is reached and no entry has expired, so that no live counter is ever dropped and no over-limit Client gets a fresh budget.
28. As a Client already tracked while the cap is reached, I want my requests handled normally within my budget, so that the cap only affects new Clients.
29. As an operator, I want the counters guarded by the server's mutex, so that concurrent requests are counted exactly and `go test -race` passes.
30. As an operator, I want exactly 60 of many concurrent requests from one Client to succeed within a Window, so that the limit holds under concurrency.
31. As an operator, I want counters kept only in process memory and reset on restart, so that the service stays a single process with no new infrastructure (ADR 0001).
32. As a maintainer, I want no new dependencies, so that the project stays standard-library only.
33. As a maintainer, I want existing callers of `NewHandler()` to keep compiling unchanged, so that `run` and current tests need no edits.

## Implementation Decisions

- **Scope.** Only the `GET /{code}` route, which also answers `HEAD`, is rate limited. `POST /links`, `GET /links/{code}`, `GET /health` and routing errors (404/405 from the mux fallback) are not limited and don't touch the counters.
- **Client identity.** The Client key is the host part of the request's remote address with the port removed, using the standard library's host/port split. If the remote address has no port, it is used as is. Forwarding headers are never read. IPv6 addresses are used whole, with no prefix grouping.
- **Algorithm.** A fixed Window per Client: one counter and one Window start time. The first request from an untracked Client, or the first after its Window has ended, starts a new Window with the count at 1. Each later request in the Window adds 1. A request is allowed while the count after adding it is at most 60. Once the count is past 60, the request is refused. Whether refused requests keep adding to the counter makes no observable difference and is the implementer's choice.
- **Order of checks.** In the visit handler, the Rate limit check runs before the Link lookup. A refused request returns immediately and never reads the Link or adds to its Visits. Allowed requests behave exactly as today: 302 to the Target, a Visit added for `GET` but not `HEAD`, and 404 for an unknown Code.
- **Refusal contract.** Status `429`, `Content-Type: application/json`, body `{"error": "too many requests"}` written by the existing error helper, and a `Retry-After` header. Its value is the time left until the Window ends, in whole seconds, rounded up, with a minimum of 1. The same contract applies when a new Client is refused because the tracking cap is full. In that case `Retry-After` is the time until the earliest tracked Window ends, rounded up, minimum 1.
- **Expiry and cap.** A Client's entry has expired once its Window has ended. An expired entry is treated as absent: the Client's next request starts a new Window. At most 10,000 Clients are tracked. When an untracked Client arrives and 10,000 are tracked, every expired entry is removed. If none have expired, the new Client is refused and nothing is evicted. A live counter is never evicted. Expired entries may also be swept at other times while the mutex is held, as long as no background goroutine is started, because the handler has no lifecycle to stop one.
- **State and concurrency.** The per-Client counters live on the existing server struct and are guarded by the server's existing mutex, following the coding standard. They are lost on restart and not shared between instances. Nothing is persisted and there's no distributed store.
- **Constants.** The limit (60), Window length (one minute) and Client cap (10,000) are unexported package constants. They are not configurable via environment or flags.
- **Clock injection (new public surface).** `NewHandler` becomes variadic over functional options: `NewHandler(opts ...Option)`. One exported option supplies the clock, a `func() time.Time` defaulting to `time.Now`. This is the only new exported API. Existing `NewHandler()` calls compile unchanged, and `run` keeps the real clock. Go 1.23 (the module's version) doesn't have `testing/synctest`, so this is how tests control Windows through the public handler without sleeping or testing unexported code.
- **Docs.** `GLOSSARY.md`, ADR 0002 and the README line under the API table already describe this behavior and were approved in the grill. The implementation must match them. If the implementation differs from them, the docs are updated, not left stale.

## Test seams

All tests go through the existing public seam named in AGENTS.md: **`shortlinks.NewHandler` exercised with `httptest`**, in the existing external `shortlinks_test` package. The only addition to that seam is the **clock option passed to `NewHandler`**, so tests can move time forward deterministically. No unexported function is tested, and `run` needs no new tests because its behavior doesn't change.

Tests set the Client by giving each `httptest` request a `RemoteAddr` (e.g. `203.0.113.7:5000`), and move time forward by advancing the fake clock between requests.

### Required HTTP seam tests

Each of these three behaviors gets at least one dedicated test at the `NewHandler` + `httptest` seam. Each test asserts only on HTTP responses.

**A. Independent Client limits.** Clients differ only by `RemoteAddr` IP.
- Client A (`203.0.113.7`) makes 60 `GET /{code}` requests, all 302, and its 61st gets 429.
- Client B (`198.51.100.9`) then makes a request at the same fake time and gets 302. It still has its full 60: B's 60th is 302 and its 61st is 429.
- A stays refused throughout, so B's requests neither use up nor restore A's budget.
- Each Client's Window is its own. Start B's Window 30 s after A's, then move the clock past the end of A's Window. A is redirected again, and B is still refused until its own Window ends.
- An IPv6 Client (`[2001:db8::1]:5000`) and a different IPv6 address in the same /64 (`[2001:db8::2]:5000`) have independent budgets.

**B. Retry-After.** It's checked on every 429 response.
- The header is present and is a positive whole number of seconds. The response has status 429, `Content-Type: application/json` and a nonempty `error` field.
- Exact values from the fake clock, with the Window starting at t=0:
  - refused at t=20.5 s gives `40` (39.5 s rounded up)
  - refused at t=59.2 s gives `1`
  - refused at t=59.999 s gives `1`, never `0`
  - refused at t=0 with 61 requests in the same instant gives `60`
- Following it works. After moving the clock forward by the advertised `Retry-After` seconds, the same Client's next request is 302.
- Allowed (302/404) responses don't have a `Retry-After` header.
- A new Client refused because the cap is full also gets a valid `Retry-After`. Moving the clock forward by that many seconds lets it in (see item 10 below).

**C. Refused requests are not Visits.**
- After 60 allowed `GET`s and then 5 refused `GET`s from one Client, `GET /links/{code}` reports `visits` = 60.
- A refused response is 429, not 302, and has no `Location` header, so the Target is never revealed.
- After the Window resets, one more allowed `GET` makes `visits` = 61. Refused requests leave nothing pending that gets counted later.
- Over-limit `HEAD` requests are also refused and add no Visits.
- Under concurrency, 100 parallel `GET`s from one Client in one Window give exactly 60 redirects, 40 refusals and `visits` = 60, and the test passes `-race`.

### Further observable behavior at the same seam

1. **Limit boundary:** 60 `GET /{code}` requests from one Client within a Window all return 302. The 61st returns 429 with the refusal contract checked in B.
2. **Window reset:** after the clock passes the end of the Window, the next request is 302 again and a full 60 are available. The Window is measured from the Client's first request, not the wall-clock minute.
3. **Check before lookup:** an over-limit Client gets 429, not 404, for an unknown Code. Unknown-Code requests within the budget return 404 and use it up.
4. **HEAD uses the budget:** a mix of `HEAD` and `GET` requests totalling 60 leaves the 61st refused. `HEAD` still adds no Visits.
5. **Direct IP only:** the same IP with different ports shares one budget. A refused Client sending a different `X-Forwarded-For` or `X-Real-IP` is still refused.
6. **Unlimited routes:** once a Client is over the limit, `POST /links`, `GET /links/{code}` and `GET /health` from that Client still succeed. Heavy use of those routes doesn't use up the budget for following Codes.
7. **Tracking cap:** 10,000 distinct IPs each making one request fill the cap. A 10,001st new IP gets 429 with `Retry-After` (see B) while their Windows are live. An already-tracked IP is still redirected. After the clock passes those Windows' end, the new IP is redirected, because expired entries were evicted.
8. **Back-compat:** all existing handler tests pass unchanged with `NewHandler()` and the default clock, and none of them comes near the limit.

## Testing Decisions

- Good tests check only external HTTP behavior: status codes, headers, JSON bodies and Visit counts read back through `GET /links/{code}`. They don't inspect the counter map, its size or eviction internals. The cap is observed only through who gets 429 and when.
- Time is controlled only through the injected clock. Tests never sleep.
- Module under test: the `shortlinks` package, through `NewHandler`.
- Prior art: the existing handler tests. The `do` helper and `httptest.NewRequest`/`NewRecorder` are the pattern, and a small variant that sets `RemoteAddr` and extra headers fits alongside it. The `createLink` helper creates Links. `TestConcurrentVisitsAreAllCounted` is the model for the concurrency test, and `TestAHeadRequestIsNotAVisit` for checking Visits after `HEAD`.
- `go vet ./...` and `go test -race ./...` must pass.

## Out of Scope

- Rate limiting `POST /links`, `GET /links/{code}`, `/health` or routing-error responses.
- Trusting `X-Forwarded-For`, `X-Real-IP`, `Forwarded` or any proxy configuration.
- Grouping IPv6 addresses by prefix (e.g. /64), or IPv4 by subnet.
- Authentication, API keys or per-key limits.
- Distributed or persistent counters (Redis etc.), or sharing limits between instances.
- Token bucket, sliding log or other algorithms (rejected in ADR 0002).
- Configuring the limit, Window or cap through environment variables, flags or a config file.
- `X-RateLimit-*` or `RateLimit` informational headers on allowed responses.
- Background sweeper goroutines.
- Metrics or logging of refusals.

## Further Notes

- Known accepted weaknesses (ADR 0002): up to 120 requests can get through around a Window boundary. Clients behind a shared NAT or proxy share one budget. A flood of distinct addresses can lock out new Clients for up to one Window.
- Three assumptions from the grill were approved with the shared understanding: unknown Codes use up the budget (429 takes precedence over 404 once over the limit), `HEAD` uses the budget, and each IPv6 address is its own Client.
- The tracking-cap test makes 10,000+ in-memory requests. That's cheap with `httptest`, but keep it a single test rather than repeating it across subtests.
