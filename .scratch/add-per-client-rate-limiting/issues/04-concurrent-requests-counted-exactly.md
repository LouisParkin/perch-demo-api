# 04: Concurrent requests are counted exactly

**What to build:** Under concurrent load, one Client gets exactly 60 redirects in a Window, with all counter access guarded by the server's mutex. Refused requests are not Visits even when racing, and nothing is left pending that gets counted later. Fix any race or over/under-counting found in the check-and-increment path.

**Blocked by:** 02

**Rating:** medium — requires modifying the request handling logic to add rate limiting checks and introduces a new exported API surface (the clock option) for testing, while requiring concurrency-safe implementation.

**Status:** ready-for-agent

Modelled on the existing `TestConcurrentVisitsAreAllCounted`, through `NewHandler` + `httptest`.

- [ ] 100 parallel `GET /{code}` requests from one Client in one Window give exactly 60 redirects (302) and 40 refusals (429).
- [ ] After that, `GET /links/{code}` reports `visits` = 60.
- [ ] The test passes under `go test -race ./...`; `go vet ./...` passes.
