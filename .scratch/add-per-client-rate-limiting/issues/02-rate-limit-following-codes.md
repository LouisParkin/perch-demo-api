# 02: Rate limit following Codes with a fixed Window

**What to build:** A Client following Codes (`GET /{code}`, which also answers `HEAD`) is limited to 60 requests per one-minute Window. The Window starts at that Client's first request, and the next request after it ends starts a fresh Window with a full budget. The 61st request in a Window is refused with `429`, `Content-Type: application/json`, body `{"error": "too many requests"}` (via the existing error helper) and a `Retry-After` header holding the whole seconds left in the Window, rounded up, minimum 1. The Rate limit check runs before the Link lookup: a refused request never reads the Link, never adds a Visit and never reveals the Target, and an over-limit Client gets 429 even for an unknown Code. Within budget, unknown Codes still return 404 and use up the budget, and `HEAD` uses the budget without adding Visits. The limit (60) and Window length are unexported constants. Counters live on the server struct guarded by the existing mutex. The Client key is the remote address host with the port removed (the whole address if it has no port); forwarding headers are never read. Expired entries are treated as absent.

**Blocked by:** 01

**Rating:** medium — several files, or a new dependency

**Status:** ready-for-agent

All tests go through `NewHandler` + `httptest`, set the Client with `RemoteAddr`, and move time with the fake clock; they assert only on HTTP responses.

- [ ] 60 `GET /{code}` requests from one Client in a Window all return 302; the 61st returns 429.
- [ ] Every 429 has `Content-Type: application/json`, a nonempty `error` field and a `Retry-After` that is a positive whole number of seconds; allowed (302/404) responses have no `Retry-After`.
- [ ] With the Window starting at t=0: refused at t=20.5s gives `40`; at t=59.2s gives `1`; at t=59.999s gives `1`, never `0`; the 61st request at t=0 gives `60`.
- [ ] After advancing the clock by the advertised `Retry-After`, the same Client's next request is 302, and a full 60 are available in the new Window; the Window is measured from the Client's first request, not the wall-clock minute.
- [ ] A refused response has no `Location` header. After 60 allowed `GET`s and 5 refused `GET`s, `GET /links/{code}` reports `visits` = 60; after the Window resets, one more allowed `GET` makes it 61.
- [ ] An over-limit Client gets 429, not 404, for an unknown Code; unknown-Code requests within budget return 404 and use up the budget.
- [ ] A mix of `HEAD` and `GET` totalling 60 leaves the 61st refused; over-limit `HEAD` is refused and adds no Visits; `HEAD` adds no Visits when allowed.
- [ ] Existing handler tests pass unchanged with the default clock.
- [ ] Standard library only; `go vet ./...` and `go test -race ./...` pass.
