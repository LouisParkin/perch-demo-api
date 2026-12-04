# 01: Clock option for NewHandler

**What to build:** Make `NewHandler` accept optional functional options, with one exported option that supplies the clock (a `func() time.Time`, defaulting to `time.Now`). This is the only new exported API and is the seam tests use to move time forward through the public handler without sleeping. Existing `NewHandler()` calls, including `run`, keep compiling and behave exactly as today. Nothing uses the clock yet beyond being stored on the server; later tickets read it to measure Windows.

**Blocked by:** None (can start immediately)

**Rating:** easy — single module, no new dependency, obvious test seam via existing NewHandler

**Status:** ready-for-agent

- [ ] `NewHandler()` with no arguments still compiles and `run` needs no edits.
- [ ] An exported option lets a caller pass a custom `func() time.Time`; with no option the real clock (`time.Now`) is used.
- [ ] A test through `NewHandler` + `httptest` constructs a handler with the clock option and confirms it works normally (back-compat of existing behaviour).
- [ ] All existing handler tests pass unchanged.
- [ ] No new dependencies; `go vet ./...` and `go test -race ./...` pass.
