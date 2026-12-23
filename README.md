# Centralized API Orchestration Engine

[![CI](https://github.com/CSroseX/Centralized-API-Orchestration-Engine/actions/workflows/ci.yml/badge.svg)](https://github.com/CSroseX/Centralized-API-Orchestration-Engine/actions/workflows/ci.yml)

An API gateway in Go. It checks API keys, limits each tenant's request rate with Redis, forwards requests to backends, and can inject faults on purpose to show how a system behaves when things break.

**Live demo:** https://centralized-api-orchestration-engine.onrender.com/demo (free hosting: the first request after a quiet period can take up to a minute)

```mermaid
flowchart LR
    client([Client]) --> observe[Logs, metrics,<br/>tracing] --> router{Router}
    router -->|/users, /orders| auth[API key<br/>check] --> chaos[Chaos] --> limit[Rate limiter] --> proxy[Reverse<br/>proxy] --> backend([Backend])
    router -->|/admin/*| admin[Admin API]
    limit <--> redis[(Redis)]
    auth -. 401 .-> client
    chaos -. 503, 504 .-> client
    limit -. 429, 503 .-> client
    proxy -. 502, 504 .-> client
```

## Features

- **Rate limiting:** a token bucket per tenant, updated atomically in Redis. If Redis is down, requests get a fast 503.
- **Chaos testing:** add delay, fail or drop requests, always for a limited time.
- **Reverse proxy:** timeouts, a body size limit, streaming and WebSocket support, graceful shutdown.
- **Observability:** Prometheus metrics, OpenTelemetry traces, JSON logs, and per-tenant usage totals.
- **Traceable requests:** each response has a request ID and a `Server-Timing` header listing the steps it went through.

## Run it

With Docker, including Redis, a mock backend, Prometheus, Grafana and Jaeger:

```sh
METRICS_PASSWORD=choose-one docker compose up --build
```

In PowerShell, run `$env:METRICS_PASSWORD="choose-one"` first, then `docker compose up --build`.

| What | Where |
| --- | --- |
| Demo page | http://localhost:8080/demo |
| Grafana dashboard | http://localhost:3000/d/api-gateway |
| Traces (Jaeger) | http://localhost:16686 |

With Go 1.27.5 or newer and Redis on `localhost:6379`:

```sh
DEMO_MODE=true go run ./cmd/gateway
```

Try it with one of the public demo keys, `sk_test_123` (tenantA) or `sk_test_456` (tenantB):

```sh
curl -i -H "X-API-Key: sk_test_123" http://localhost:8080/users
```

## Endpoints

| Endpoint | Access | Purpose |
| --- | --- | --- |
| `/users`, `/orders` and paths below them | API key | Forwarded to a backend |
| `GET /demo`, `GET /about` | Public | Demo and architecture pages. `/` redirects to the demo, whose buttons need `DEMO_MODE=true` |
| `GET /health` | Public | Is the process up? |
| `GET /ready` | Public | Can it serve traffic? Checks Redis |
| `POST /admin/chaos` | Admin token | Start chaos. In demo mode, visitors may start short bursts |
| `GET /admin/chaos/status` | Admin token | Chaos state and counters. Public in demo mode |
| `POST /admin/chaos/recover` | Admin token | Stop chaos now |
| `GET /admin/analytics?tenant=ID` | Admin token | One tenant's usage by route |
| `GET /admin/metrics` | Admin token | Metrics as JSON |
| `GET /metrics` | Basic auth | Metrics for Prometheus |

The admin token goes in an `Authorization: Bearer ...` header. Errors from the gateway are JSON: `{"error": "rate_limited", "message": "..."}`.

### Chaos

```sh
curl -X POST http://localhost:8080/admin/chaos -d '{"slow_ms": 1000, "drop_percent": 20, "duration_sec": 15}'
```

| Field | Meaning | Admin limit | Visitor limit |
| --- | --- | --- | --- |
| `duration_sec` | How long chaos lasts (required) | 600 | 20, then a 10 second pause |
| `slow_ms` | Delay added to each request | 30000 | 3000 |
| `drop_percent` | Share of requests dropped with 504 | 100 | 100 |
| `fail_backend` | Answer every request with 503 | | |
| `route` | `/users` or `/orders`; empty means both | | |

Chaos state lives in one gateway process. With several instances, each has its own.

## Settings

The gateway refuses to start if a setting is invalid and says which one.

| Variable | Default | Purpose |
| --- | --- | --- |
| `DEMO_MODE` | `false` | Use the demo tenants and built-in mock backends, and allow short public chaos bursts |
| `USER_SERVICE_URL`, `ORDER_SERVICE_URL` | required, except in demo mode | Backend addresses |
| `TENANTS_FILE` | required, except in demo mode | JSON file with tenants, see below |
| `REDIS_URL` | `localhost:6379` | `host:port`, `redis://` or `rediss://` (TLS) |
| `REDIS_TIMEOUT` | `1s` | Longest wait for Redis per request |
| `RATE_LIMIT_PER_MINUTE` | `100` | Tokens added per minute, per tenant |
| `RATE_LIMIT_BURST` | same as above | Bucket size: requests that may arrive at once |
| `UPSTREAM_TIMEOUT` | `10s` | How long a backend may take to start answering |
| `MAX_BODY_BYTES` | `10485760` | Largest request body |
| `ADMIN_TOKEN` | none | Enables the admin endpoints |
| `METRICS_USERNAME`, `METRICS_PASSWORD` | `grafana`, none | Login for `/metrics`, which is off without a password |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | none | Where to send traces. Other standard `OTEL_*` variables work too |
| `PORT` | `8080` | Port to listen on |

A tenants file, with an optional limit per tenant:

```json
[
  {"id": "acme", "name": "Acme", "key_sha256": "<SHA-256 of the key, in hex>", "rate_limit_per_minute": 500, "rate_limit_burst": 50}
]
```

A token bucket allows a full burst and then the steady rate. With the defaults, that is 100 requests at once and up to 200 in the first minute. Lower `RATE_LIMIT_BURST` for a stricter first minute.

## Performance

Measured on 2026-12-23 with `cmd/loadtest`, 8 seconds per run, against the compose setup with the rate limit raised so that nothing is rejected. Logging and tracing were on. The load test, gateway, backend and Redis shared one 4-CPU Docker machine, so treat the numbers as a comparison, not a capacity.

| Clients | Target | Successful requests/s | p50 | p99 | Other statuses |
| --- | --- | --- | --- | --- | --- |
| 10 | Backend directly | 23,167 | 0.27 ms | 2.7 ms | none |
| 10 | Through the gateway | 2,323 | 3.5 ms | 15.8 ms | none |
| 50 | Backend directly | 26,189 | 1.2 ms | 10.7 ms | none |
| 50 | Through the gateway | 2,801 | 15.1 ms | 65.0 ms | none |

To repeat it, start the setup with `RATE_LIMIT_PER_MINUTE=100000000` and run `go run ./cmd/loadtest -clients 10 -duration 8s`.

## Development

```sh
go test -race ./...
```

Tests need no other services. CI also checks formatting, `go vet`, known vulnerabilities and the Docker build.

| Path | Contents |
| --- | --- |
| `cmd/gateway`, `cmd/mock-backend`, `cmd/loadtest` | Programs |
| `internal/gateway` | Wiring, routes and end-to-end tests |
| `internal/` | One package per concern |
| `web/` | Demo and about pages |
| `deploy/` | Prometheus and Grafana configuration |

## License

[MIT](LICENSE)
