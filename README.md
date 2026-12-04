# perch-demo-api

A small link shortener, **Shortlinks**, that serves as the demo Project for [Perch](https://github.com/LouisParkin/Perch). Perch's demo runs `perch feature "add rate limiting"` against this repo and ends with a draft pull request.

## API

| Method and path | What it does |
|---|---|
| `POST /links` | Create a Link from `{"target": "<url>"}`, optionally with `"code"`. Returns `201` with the Link; `400` for a malformed body or an invalid Target or Code, `409` if the Code is taken, `413` for a body over 16 KiB. |
| `GET /{code}` | Redirect (`302`) to the Link's Target and count a Visit; `404` for an unknown Code. |
| `GET /links/{code}` | The Link's Code, Target and Visit count. |
| `GET /health` | `{"status":"ok"}`. |

`GET /{code}` is limited to 60 requests per minute per client IP. Requests over the limit get `429` with `Retry-After` and are not counted as Visits. At most 10,000 client IPs are tracked at once; while that many have live Windows, a new client IP also gets `429` until the earliest Window ends ([ADR 0002](docs/adr/0002-per-client-fixed-window-rate-limit.md)).

Links are kept in memory and are lost on restart ([ADR 0001](docs/adr/0001-in-memory-store.md)). Domain terms are defined in [GLOSSARY.md](GLOSSARY.md).

## Run and test

```sh
go run ./cmd/shortlinks          # listens on :8080; set ADDR to change it
go test -race ./...
```

## Resetting after a demo run

Perch works on `perch/*` branches and opens draft pull requests from them, so `main` is never touched. To reset, delete those branches on GitHub, which also closes their pull requests, and clean up locally:

```sh
git switch main
git ls-remote --heads origin 'refs/heads/perch/*' | sed 's#.*refs/heads/##' | xargs -r -n1 git push origin --delete
git worktree list --porcelain | awk '/^worktree .*\/\.perch\/worktrees\//{print $2}' | xargs -r -n1 git worktree remove --force
git for-each-ref --format='%(refname:short)' refs/heads/perch/ | xargs -r git branch -D
rm -rf .perch
```
