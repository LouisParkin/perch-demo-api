# Add per-Client rate limiting for Code follows

## Summary

```text
internal/shortlinks/
├── handler.go          # owns request routing
├── ratelimit_test.go   # validates fixed-window logic
├── clients_test.go     # validates 10k client cap
└── client_cap_test.go  # validates eviction behavior
```

```mermaid
sequenceDiagram
    participant User
    participant Handler
    participant ClientStore
    participant RateLimiter

    User->>Handler: GET /{code}
    Handler->>Handler: Identify Client by IP
    Handler->>RateLimiter: allow(ClientIP)
    alt Within Limit (< 60/min)
        RateLimiter-->>Handler: true
        Handler->>Handler: Increment Visit
        Handler-->>User: 302 Redirect
    else Rate Limited
        RateLimiter-->>Handler: false
        Handler-->>User: 429 Too Many Requests
    end
```

## Evidence

- **Before:** `GET /{code}` returns 302 regardless of frequency; no 429 responses.
- **After:** `GET /{code}` returns 429 with `Retry-After` header after 60 requests per Client per minute.

```text
ratelimit_test.go
+ TestRateLimitExceeded
+ TestRateLimitReset
+ TestConcurrentRequestsCountedExactly

clients_test.go
+ TestClientCap10000
+ TestEvictionOnNewClient
```

## Merge Danger

**Door:** two-way

**Blast Radius:** 429 errors for high-frequency users; no impact on unlimited routes (Links, Health).
