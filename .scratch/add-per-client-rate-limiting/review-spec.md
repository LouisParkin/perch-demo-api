# Code review: add-per-client-rate-limiting

Fixed point: `c866d5c42dd8669efa13d738d9da5dda3b1aa531` (plan Checkpoint). Diff: `git diff c866d5c…HEAD` (commits implement/01–05).
Spec: `.scratch/add-per-client-rate-limiting/spec.md`. This run covers only the Spec axis. A separate run covers Standards.

## Spec

**Verdict: the diff implements the Spec faithfully. It has no missing requirements and no wrong behaviour. The three notes below are minor.**

### (a) Missing or partial requirements

None. I checked each Implementation Decision against `handler.go`:

- **Scope.** Only `visit` (`GET /{code}`, which also answers `HEAD`) calls `allowFollow`. Other routes and the mux fallback never touch `s.windows`.
- **Client identity.** `clientKey` uses `net.SplitHostPort` and falls back to `RemoteAddr` when there is no port. It reads no headers and applies no IPv6 grouping.
- **Algorithm.** The first request, or the first after a Window ends, starts a new Window. A request is allowed while the count is below 60 before adding it, so the count after adding is at most 60. Refused requests do not add to the count, which the spec leaves to the implementer.
- **Order of checks.** The Rate limit check runs before `s.links[...]` and returns before any lookup or Visit.
- **Refusal contract.** The response has `Retry-After` and `writeError(w, 429, "too many requests")`. `retrySeconds` rounds up with a minimum of 1. A refusal because the cap is full uses the earliest live Window's end.
- **Expiry and cap.** When the cap is reached, only expired entries are swept. Live counters are never evicted, and an already-tracked Client skips the cap check (story 28). No goroutine is started.
- **State and concurrency.** The counters live on `server` and are guarded by `s.mu`.
- **Constants.** `rateLimit`, `rateLimitWindow` and `maxTrackedClients` are unexported.
- **Clock injection.** `NewHandler(opts ...Option)` with `WithClock` defaulting to `time.Now`, so existing `NewHandler()` calls still compile.

The tests cover every item under Test seams A, B and C and Further observable behavior 1–8, all through `NewHandler` and `httptest`.

### (b) Behaviour not asked for (scope creep)

1. **Nil clock is ignored.** `WithClock(nil)` keeps `time.Now`. The spec only says the option "supplies the clock … defaulting to `time.Now`" (Implementation Decisions, Clock injection). The guard is harmless defensive behaviour, but nobody asked for it.
2. **README extended.** The README now describes the 10,000-Client cap. The spec allows this ("If the implementation differs from them, the docs are updated"). The new sentence matches the implementation and ADR 0002.
3. `TestForwardingHeadersAreIgnored` also checks the `Forwarded` header. Out of Scope lists it among headers that are not trusted, so the test is consistent with the spec.

### (c) Implemented, but possibly wrong

1. **The cap test follows a fixed wait, not the advertised `Retry-After`.** The spec says: "A new Client refused because the cap is full also gets a valid `Retry-After`. Moving the clock forward by that many seconds lets it in". `TestNewClientsAreRefusedWhileTenThousandLiveClientsAreTracked` advances a hard-coded `60e9` rather than `time.Duration(secs) * time.Second`. It does assert `secs == 60` first, so the behaviour is covered. But if that assertion fails, the test checks a different wait than the one the server advertised. This is a judgement call on test fidelity, not a behaviour bug.
2. **Expired entries are swept only when the cap is full.** User story 24 asks that "a Client's entry … expire when its Window ends, so that memory doesn't grow with every Client ever seen". Expired entries are treated as absent and memory stays bounded by the 10,000 cap. The spec explicitly makes sweeping at other times optional ("Expired entries may also be swept at other times"). So this meets the spec, but up to 10,000 stale entries can stay resident until the cap is reached.

**Summary (Spec axis):** 0 blocking findings and 5 minor notes. The most notable is (c)1: the cap test advances a hard-coded 60 s instead of the advertised `Retry-After`.
