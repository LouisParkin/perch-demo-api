# 05: Bound tracked Clients at 10,000 and confirm docs

**What to build:** No more than 10,000 Clients are tracked at once (an unexported constant). When an untracked Client arrives and the cap is full, every expired entry is removed first; if none has expired, the new Client is refused with the same 429 contract as an over-limit request, with `Retry-After` set to the time until the earliest tracked Window ends (rounded up, minimum 1). A live counter is never evicted, so no over-limit Client gets a fresh budget. Already-tracked Clients are handled normally within their budget while the cap is full. No background goroutine is started; expired entries may also be swept while the mutex is held. Finally, check that `GLOSSARY.md`, ADR 0002 and the README line under the API table match the implemented behaviour, and update them if not.

**Blocked by:** 02

**Rating:** medium — several files, or a new dependency

**Status:** ready-for-agent

Use a single test (not repeated across subtests) through `NewHandler` + `httptest` with the fake clock; assert only on HTTP behaviour, never on the counter map.

- [ ] 10,000 distinct IPs each make one request and are redirected, filling the cap.
- [ ] A 10,001st new IP while those Windows are live gets 429 with the refusal contract and a valid `Retry-After`.
- [ ] An already-tracked IP is still redirected while the cap is full.
- [ ] After advancing the clock by the advertised `Retry-After`, the new IP is redirected, because expired entries were evicted.
- [ ] Docs (`GLOSSARY.md`, ADR 0002, README API note) agree with the implementation, or are updated to.
- [ ] Standard library only; `go vet ./...` and `go test -race ./...` pass.
