# Shortlinks

## Coding standards

- Standard library only; no third-party modules.
- Use the domain terms in `GLOSSARY.md` (Link, Code, Target, Visit) in names, messages and tests.
- Errors are JSON objects of the form `{"error": "<message>"}` with a matching HTTP status.
- Shared state is guarded by the server's mutex; never hand out pointers into the store.
- Test behaviour through the HTTP handler (`shortlinks.NewHandler`) with `httptest`, or through `run` for process startup; don't test unexported functions.
- `go vet ./...` and `go test -race ./...` must pass.
