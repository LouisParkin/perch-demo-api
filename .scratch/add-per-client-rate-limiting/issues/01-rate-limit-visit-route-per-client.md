# 01: Rate Limit following a Code, per Client

**What to build:** Following a Code (`GET /{code}`, including `HEAD`) is subject to a per-Client Rate Limit of 60 requests in a fixed one-minute window that starts at the Client's first such request. The Client is the host part of the direct remote address (port removed; the whole value if it cannot be split); `X-Forwarded-For` and `X-Real-IP` are never read. The check happens before the Link lookup, so `HEAD` and unknown Codes (404) count too. A request over the limit gets `429` with `{"error": "too many requests"}` through the existing JSON error writer, never redirects and is never a Visit. Rate Limit state lives on the server and is guarded by the server's mutex. Only the Visit route calls the limiter. Creating Links, reading Link details, `/health` and unmatched routes behave exactly as today. A Client whose window has passed starts a fresh window, but this ticket may rely on real time only for behaviour that does not need waiting (rollover is covered in ticket 02). Use the glossary terms Client and Rate Limit; avoid user, caller, visitor, throttle and quota. No new dependencies.

**Blocked by:** None (can start immediately)

**Rating:** medium — Ticket is a single-module change, but the Spec flags concurrency (mutex-guarded shared state, race test) and the risky fixed-window/Client-identity logic, so it sits between easy and hard.

**Status:** ready-for-agent

- [ ] Client A (`192.0.2.1:1234`) gets `302` with the right `Location` for 60 requests and `429` on the 61st; Client B (`198.51.100.7:1234`) then independently gets 60 `302`s and a `429`, and A is still refused afterwards
- [ ] The same IP on different ports shares one budget
- [ ] Changing `X-Forwarded-For` or `X-Real-IP` between requests from one remote address does not create a new Client
- [ ] An IPv6 Client (`[2001:db8::1]:1234`) is separate from any IPv4 Client
- [ ] A refused request has status `429`, `Content-Type: application/json`, body `{"error": "too many requests"}` and no `Location`
- [ ] After 60 allowed GETs and 10 refused ones, `GET /links/{code}` reports `visits: 60`; with two Clients each going over, Visits equal the total allowed GETs (120)
- [ ] Allowed and refused `HEAD /{code}` requests add no Visit, and `HEAD` and unknown-Code requests use up the budget so the next `GET /{code}` is refused
- [ ] After a Client's budget is used up, `POST /links`, `GET /links/{code}`, `GET /health` and an unmatched route (JSON 404/405) behave as before
- [ ] Under `-race`, many simultaneous requests from one Client give exactly 60 `302`s, the rest `429`, and exactly 60 Visits
- [ ] Existing tests, including the 50-Visit concurrent test, still pass; `go vet ./...` and `go test -race ./...` pass
- [ ] Tests go only through `shortlinks.NewHandler` with `httptest`, setting the Client via `RemoteAddr` (extend the `do` helper or add a variant); no unexported functions are tested
