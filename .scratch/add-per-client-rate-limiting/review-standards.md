## Standards

Fixed point `c866d5c42dd8669efa13d738d9da5dda3b1aa531`, diff `git diff c866d5c…HEAD`.

Sources read: `AGENTS.md` (coding standards), `GLOSSARY.md` (domain terms), and the smell baseline. No `CLAUDE.md`, `CONTRIBUTING.md` or `CODING_STANDARDS.md` exists. Reviewed in this context, with no sub-agents. `go vet ./...` and `go test -race ./...` were not run because this stage has no shell, so that AGENTS.md rule is unverified.

### Documented standards

1. **Domain terms in names and tests** (AGENTS.md; GLOSSARY.md, Rate limit). Soft breach. The concept the glossary calls the **Rate limit** is called "budget" in test names: `TestClientsHaveIndependentBudgets` and `TestOtherRoutesDoNotUseUpTheBudgetForFollowingCodes` (clients_test.go), and `TestUnknownCodesUseTheBudgetAndAreRefusedOverTheLimit` and `TestHeadRequestsUseTheBudgetButAreNotVisits` (ratelimit_test.go). "Budget" is not on the glossary's avoid list, so this is a judgement call. Suggested wording: "Rate limit" or "Window", e.g. `TestClientsHaveIndependentRateLimits`.

Checked and conforming: stdlib only; 429, 404 and 405 use the `{"error": ...}` shape via `writeError`; `allowFollow` and `visit` access `s.windows` and `s.links` under `s.mu` and hand out no pointers; tests go through `NewHandler` and `httptest` and test no unexported functions. `handler.go` uses Client, Window and Rate limit correctly.

### Smell baseline (all judgement calls)

2. **Duplicated Code: window expiry**, handler.go:211 and handler.go:221. The expression `!now.Before(x.start.Add(rateLimitWindow))` appears twice, once in the eviction loop and once in the window reset. Possible fix: extract `windowEnded(cw clientWindow, now time.Time) bool`.

3. **Duplicated Code: test fixtures**. The literal `{"target":"https://example.com"}` appears six times (five times in ratelimit_test.go, once in concurrent_clients_test.go) even though `body` exists in clients_test.go. `TestOtherRoutesStayAvailableToAClientOverTheLimit` and `TestOtherRoutesDoNotUseUpTheBudgetForFollowingCodes` each hand-build a POST with `httptest.NewRequest`, `RemoteAddr` and `ServeHTTP`, the same steps `doFrom` performs for bodiless requests. `TestForwardingHeadersAreIgnored` repeats them too. Possible fix: use `body` everywhere and give `doFrom` a body parameter.

4. **Mysterious Name: `body`** (clients_test.go:11). A package-level constant named `body` is a link-creation JSON payload, and it is used from other files. A name such as `createLinkBody` would say what it holds.

5. **Magic number: `60e9`** (client_cap_test.go, `clock.Advance(60e9)`). The other tests write `time.Minute` or `30 * time.Second`.

Considered and not flagged: `WithClock` and the `Option` type exist for test determinism, which the spec's Window timing needs, so they are not Speculative Generality. A `string` client key is not flagged as Primitive Obsession because it is used in one map and one function.

### Summary

Hard violations: none. Documented-standard findings: 1 (soft, item 1). Baseline findings: 4 (items 2 to 5). Worst within this axis: item 1, the "budget" naming against the domain-term rule.
