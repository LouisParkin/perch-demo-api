# Rate-limit Visits per Client with an in-memory fixed window

Following a Code (`GET /{code}`) is limited to 60 requests per Client per fixed one-minute window. The window starts at the Client's first request. The Client is the direct remote IP address. The counters live in process memory, alongside the Links (ADR 0001). This protects Visit counts and the service from one noisy Client without needing storage, authentication or dependencies.

## Considered Options

- **Global limit instead of per-Client.** This is simpler, and its memory use doesn't grow with the number of Clients. It was rejected because a single abusive Client would use up the shared budget and lock out every other Client.
- **Token bucket or sliding window instead of a fixed window.** These smooth out bursts. We chose the fixed window because it needs only a count and a start time per Client, and its behaviour is easy to state and test. The accepted cost is that a Client can make up to 120 requests in a short period that spans the end of one window and the start of the next.
- **Trusting `X-Forwarded-For` / `X-Real-IP`.** Rejected. There is no trusted proxy in front of the service, so a Client could forge these headers to get a fresh budget on every request.
- **Limiting `POST /links` and `GET /links/{code}` as well.** Out of scope for now. Only the Visit route is limited, and `/health` always stays unrestricted.

## Consequences

- At most 10,000 Clients are tracked at once. When a Client that isn't tracked arrives and the table is full, expired entries are evicted first. If none have expired, the new Client is refused with a 429. We do this rather than evict a live counter, because evicting it would reset that Client's budget.
- A refused request returns `429` with `{"error": ...}` and `Retry-After` set to the time left in that Client's window. It never redirects and never counts as a Visit.
- Every Client behind a shared NAT or proxy gets the same single budget. Counters reset when the process restarts, and every instance would keep its own counters if the service were ever scaled out.
