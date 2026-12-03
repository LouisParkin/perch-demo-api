# 03: Cap tracked Clients at 10,000

**What to build:** Rate Limit tracking holds at most 10,000 Clients so a flood of distinct addresses cannot exhaust memory. When an untracked Client arrives and the table is full, every entry whose window has passed is removed first. If the table is still full, the new Client is refused with `429`, the same JSON error body as other refusals, and a `Retry-After` equal to the time until the earliest tracked window ends, rounded up, minimum 1. A Client that is already tracked is never refused because the table is full and its live counter is never dropped or reset by other Clients arriving. Eviction is lazy, with no background goroutine, and the cap is a fixed constant.

**Blocked by:** 02

**Rating:** medium — one module (shortlinks handler/limiter) with a bounded table, lazy eviction and a 429 path, but no new dependency and an obvious injected-clock test seam.

**Status:** ready-for-agent

- [ ] With 10,000 live Clients tracked (10,000 distinct addresses), a new Client gets `429` with body `{"error": "too many requests"}` and `Retry-After` of at least 1, and no Visit is recorded
- [ ] The `Retry-After` for a full-table refusal reflects the earliest tracked window's end, rounded up
- [ ] A tracked Client is still served up to its own 60-request limit while the table is full
- [ ] After the clock moves past the windows, a new Client is admitted because expired entries are evicted
- [ ] Tests use the injected clock and go only through `shortlinks.NewHandler`; `go vet ./...` and `go test -race ./...` pass
