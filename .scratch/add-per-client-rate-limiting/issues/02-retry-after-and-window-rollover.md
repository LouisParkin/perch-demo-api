# 02: Retry-After and window rollover with an injectable clock

**What to build:** `NewHandler` accepts optional variadic configuration (existing `NewHandler()` calls, `run` and `main` stay unchanged), with one exported option that supplies the clock, defaulting to `time.Now`. With it, a refused request carries a `Retry-After` header with the whole number of seconds left in that Client's own window, rounded up, minimum 1. Once a Client's window has passed (now ≥ start + 1 minute), its next request redirects and starts a fresh window with a full 60-request budget, so the window is anchored at the Client's first request rather than a clock-minute boundary. The limit (60), window (1 minute) and cap are fixed constants, not configurable. Allowed requests have no `Retry-After`. Expired entries are dropped lazily; no background goroutine.

**Blocked by:** 01

**Rating:** medium — Touches only the Visit route in one Go package (about 2 files), but it needs an exported option on `NewHandler`, and the clock injection and window logic interact with the server mutex and the `Retry-After` math.

**Status:** ready-for-agent

- [ ] For a window started at T0, a refusal at T0+0s has `Retry-After: 60`, at T0+29.8s has `31`, and at T0+59.5s has `1`
- [ ] If Client B's window started 20s after Client A's, at the same moment B's `Retry-After` is 20s larger than A's
- [ ] Once the clock passes T0+60s the same Client gets `302` again and gets a new 60-request budget
- [ ] The window starts at the Client's first request, not at a clock-minute boundary
- [ ] `302` responses have no `Retry-After` header
- [ ] `NewHandler()` with no options still works unchanged and uses real time
- [ ] Tests inject the clock through the option and never wait real time; `go vet ./...` and `go test -race ./...` pass
