# Request Rate Limiting

**Audience:** Platform administrators deploying OSAC and developers
integrating with its API.

**Feature:** OSAC-4385 — request rate limiting on the fulfillment gRPC
and REST endpoints.

## Overview

OSAC enforces an optional per-source-IP rate limit on its public API.
The limiter sits **first** in the gRPC interceptor chain — before
metrics, logging, validation, authentication, and database access — so
a rejected request costs only the bucket check.

The limiter is **per-replica**: each pod enforces its own rate, so N
pods means N× the effective quota per client. This is a documented,
accepted limit; a distributed cross-replica limiter is a future
increment tracked in OSAC-5880.

## Two buckets

| Bucket | Applies to | Default rate | Default burst |
|---|---|---|---|
| **Default** | Authenticated API methods | 10 req/s per client IP | 20 |
| **Anonymous** | Capabilities, JWKS, Health | 100 req/s per client IP | 200 |

Anonymous endpoints get a higher limit because they serve
authentication bootstrap (JWKS key discovery, capability negotiation)
and health probes — legitimate traffic that shouldn't be throttled by
the default bucket.

## Client identification

The rate limiter keys on the client's source IP:

- **Direct connections:** the peer IP from the TCP connection.
- **Behind a proxy:** if the peer IP is in the
  `--rate-limit-trusted-proxy-cidrs` allowlist, the last entry of the
  `X-Forwarded-For` header is used (multi-hop safe). Headers from
  non-allowlisted sources are ignored.

## Enabling the limiter

All flags default to **off**. Enable per deployment:

```
--rate-limit-enable=true
--rate-limit-rate=10          # req/s per client (default)
--rate-limit-burst=20         # burst capacity per client
--rate-limit-anonymous-rate=100
--rate-limit-anonymous-burst=200
--rate-limit-trusted-proxy-cidrs="10.0.0.0/8"
--rate-limit-exempt-keys="10.42.0.1,10.42.0.2"
```

When disabled, pass-through no-op interceptors are used (zero overhead).

## Error contract

### gRPC

Rejected requests return `RESOURCE_EXHAUSTED` with a `RetryInfo` status
detail containing the retry delay:

```protobuf
status: RESOURCE_EXHAUSTED
message: "rate limit exceeded for <key>: retry after <delay>"
details:
  - type: RetryInfo
    retry_delay: <seconds>
```

### REST (HTTP)

grpc-gateway maps `RESOURCE_EXHAUSTED` to **HTTP 429** with a
**`Retry-After`** header (in seconds) extracted from the `RetryInfo`:

```
HTTP/1.1 429 Too Many Requests
Retry-After: 1
Content-Type: application/json
{"code": 8, "message": "rate limit exceeded..."}
```

### Client retry guidance

- **gRPC clients:** read the `RetryInfo` from the status details and
  retry after the specified delay.
- **REST clients:** honor the `Retry-After` header; retry after the
  specified number of seconds.
- **UI / CLI:** exponential backoff with the server-provided delay as
  the initial wait is recommended.

## Exemptions

- **Internal callers** (CSI driver, controller, event-publisher,
  reconciler): exempt by default via `--rate-limit-exempt-keys` or by
  configuring the cluster CIDR.
- **Anonymous endpoints** (Capabilities, JWKS, Health): use the
  separate higher bucket, not the default.

## Watch streams

Watch streams are rate-limited at **establishment** (the `NewStream`
call), not per-message. An established stream is never throttled
mid-flow — the client can receive events indefinitely.

## Fail-open behavior

The limiter fails open on internal error — a bug in the limiter never
blocks legitimate traffic. Rejections are counted, logged at debug
level (with the client IP hashed, not plaintext), and surfaced via the
`rate_limited_requests_total` metric.

## Observability

| Surface | What it tells you |
|---|---|
| `rate_limited_requests_total{surface, result}` | Rejection/allowed/error counts per surface (grpc-unary, grpc-stream, rest) |
| Structured debug log per rejection | Key hash, retry delay, surface |
| gRPC/REST error responses | Client-visible rejection with retry delay |

## Per-replica semantics

If the fulfillment gRPC server runs with 3 replicas, each enforcing
10 req/s per client, the effective per-client limit is 30 req/s
(distributed by the router's round-robin). This is documented and
accepted; a distributed limiter (Kuadrant/Limitador pattern) is the
future path.

## Helm values

Chart values are exposed under `rateLimit.*` in the
`fulfillment-service` chart. See the chart's `values.yaml` for the
full set. The Enclave Wizard does not expose these knobs — they are
non-negotiable deployment-level settings.

## Related

- [OSAC-4385](https://redhat.atlassian.net/browse/OSAC-4385) — the Epic
- [OSAC-5880](https://redhat.atlassian.net/browse/OSAC-5880) — MCP
  cross-replica limits (deferred)
- [OSAC-4384](https://redhat.atlassian.net/browse/OSAC-4384) — auth
  chain DoS (sibling security finding)
