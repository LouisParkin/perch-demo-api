# 03: Independent Clients by direct IP, other routes unlimited

**What to build:** Each Client has its own budget and Window, identified only by the direct connection IP. Different IPs never affect each other; the same IP on different ports shares one budget; `X-Forwarded-For`, `X-Real-IP` and similar headers are ignored; each distinct IPv6 address is its own Client with no prefix grouping. The Rate limit applies only to `GET /{code}`: `POST /links`, `GET /links/{code}`, `GET /health` and mux 404/405 routing errors stay unlimited, never touch the counters and never use up a Client's budget for following Codes, even for a Client that is already over the limit. This ticket verifies and, where ticket 02 fell short, fixes this behaviour.

**Blocked by:** 02

**Rating:** medium — several files, or a new dependency

**Status:** ready-for-agent

All tests go through `NewHandler` + `httptest` with `RemoteAddr` and the fake clock.

- [ ] Client A (`203.0.113.7`) makes 60 requests (all 302) and its 61st gets 429. Client B (`198.51.100.9`) then gets 302 at the same fake time, its 60th is 302 and its 61st is 429; A stays refused throughout.
- [ ] Windows are independent: with B's Window started 30s after A's, moving the clock past the end of A's Window redirects A again while B is still refused until its own Window ends.
- [ ] `[2001:db8::1]:5000` and `[2001:db8::2]:5000` (same /64) have independent budgets.
- [ ] The same IP with different ports shares one budget.
- [ ] A refused Client sending a different `X-Forwarded-For` or `X-Real-IP` is still refused.
- [ ] Once a Client is over the limit, `POST /links`, `GET /links/{code}` and `GET /health` from it still succeed.
- [ ] Heavy use of `POST /links`, `GET /links/{code}` and `GET /health` leaves the Client's full 60 budget for following Codes.
- [ ] `go vet ./...` and `go test -race ./...` pass.
