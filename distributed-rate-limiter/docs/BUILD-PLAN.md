# Project 02 — Distributed Rate Limiter & API Gateway

## Build Plan

Estimated **6–9 days** solo. Each phase is a working, demoable milestone — you always have
something that runs. Build the milestone right after reading the matching study-guide topic.

Language: **Go**. Datastore: **Redis**. Everything runs locally via **docker-compose**.

---

## Target architecture

```
                       ┌─────────────────────────────────────────┐
   client ──▶ :8080 ──▶│  Gateway (Go, N instances)               │──▶ backend A
                       │                                          │──▶ backend B
                       │  middleware chain:                       │   (round-robin,
                       │   1. metrics   2. rate-limit   3. proxy  │    health-checked)
                       └──────────────┬───────────────────────────┘
                                      │ atomic Lua (EVALSHA)
                                      ▼
                              ┌──────────────┐        ┌────────────┐
                              │    Redis     │◀───────│ Prometheus │──▶ Grafana
                              │ (shared      │ scrape │  (/metrics)│    dashboard
                              │  counters)   │        └────────────┘
                              └──────────────┘
```

The gateway is **stateless** — all rate-limit state lives in Redis — so you can run as many
instances as you like behind a load balancer and the limit stays globally correct.

---

## Phase 0 — Scaffold (½ day)
**Goal:** a Go service that proxies to a backend, running in Docker.
- `go mod init github.com/Aadi071/distributed-rate-limiter`
- Suggested layout:
  ```
  cmd/gateway/main.go        # entrypoint, wiring
  internal/proxy/            # reverse proxy + upstream pool
  internal/limiter/          # algorithms + Redis client + Lua
  internal/middleware/       # metrics, ratelimit, recover
  internal/config/           # env-driven config
  deploy/docker-compose.yml  # gateway + redis + a demo backend + prometheus + grafana
  loadtest/                  # k6 scripts
  ```
- A trivial "echo" backend (a few lines of Go) to proxy to.
- **Milestone:** `curl localhost:8080/` returns the backend's response through the gateway.

## Phase 1 — Reverse proxy + middleware chain (1 day) — *Topic 4, 3*
**Goal:** clean gateway with pluggable middleware.
- Build the proxy on `httputil.ReverseProxy`; set forwarded headers; add an `ErrorHandler` for a
  502 when upstream is down.
- Middleware type `func(http.Handler) http.Handler`; add a `recover` middleware and a
  request-logging one first.
- Round-robin across a list of backends; add a periodic health check that drops unhealthy ones.
- Everything carries `context.Context`; run with `-race`.
- **Milestone:** requests round-robin across two backends; killing one is handled gracefully.

## Phase 2 — In-memory rate limiter (1 day) — *Topic 1*
**Goal:** the algorithms, correct in a single instance first.
- Implement a `Limiter` interface with `Allow(clientID) (bool, Result)`.
- Implement **token bucket** and **fixed window** in-memory (guarded by a mutex), plus **sliding
  window counter** for comparison.
- Rate-limit middleware keys off client identity (API key header, else IP); returns **429** with
  `Retry-After`, `X-RateLimit-Limit`, `X-RateLimit-Remaining` on reject.
- Unit-test each algorithm, including the fixed-window boundary-burst case; `-race` the middleware.
- **Milestone:** a single instance correctly throttles a client; tests prove each algorithm's
  behavior.

## Phase 3 — Make it distributed with Redis + Lua (1.5 days) — *Topic 2, 5*
**Goal:** correctness across many instances — the core of the project.
- Add a Redis-backed implementation of the `Limiter` interface (swap it in behind the same
  interface — no middleware changes).
- Write the **token-bucket Lua script**: read tokens + last-refill, compute refill by elapsed
  time, decrement if available, set TTL, return allow/deny + remaining. Load with `SCRIPT LOAD`,
  call with `EVALSHA`.
- Handle the **Redis-down policy** explicitly: short timeout via context; documented fail-open
  **or** fail-closed (make it a config flag).
- **Milestone:** run **two** gateway instances against one Redis; hammer a client through both and
  confirm the *combined* allowed rate equals the limit (not 2×). This is the headline result.

## Phase 4 — Observability (1 day) — *Topic 6*
**Goal:** see it working.
- `prometheus/client_golang`: counters (requests_total, rejected_total by `decision`/`status`),
  a gauge (in-flight), a latency **histogram** (labeled by `route`, `status`). Expose `/metrics`.
- docker-compose adds Prometheus (scrape config) + Grafana (provisioned datasource + dashboard).
- Build a dashboard: request rate, rejection ratio, p95/p99 latency.
- **Milestone:** Grafana shows live traffic and the rejection ratio jumping when you exceed the
  limit.

## Phase 5 — Load test + prove it (1 day) — *Topic 7*
**Goal:** the graph for your README.
- k6 script: ramp a single client to ~3× the limit; a second scenario for a quiet-then-burst
  client (shows token-bucket burst tolerance).
- Capture the k6 summary (throughput, p95/p99, status breakdown) and a Grafana screenshot.
- Write it up: what limit, what load, what you observed, and that latency stayed flat.
- **Milestone:** README shows "configured 100 req/s → drove 300 → ~100 allowed, rest 429,
  p99 flat."

## Phase 6 — Polish & harden (1–2 days, optional but resume-worthy)
- Config via env (limits, algorithm choice, backends, fail-open/closed).
- Graceful shutdown (drain in-flight on SIGTERM), sensible timeouts everywhere.
- **Per-route / per-tier limits** (e.g. auth'd clients get a higher bucket).
- GitHub Actions CI: `go vet`, `go test -race`, build.
- README with the architecture diagram, the load-test graph, and the "what I'd do at scale"
  section (local counters + reconciliation, Redis cluster, consistent hashing).

---

## Definition of done
- Multiple stateless gateway instances enforce a **single global limit** via atomic Redis Lua.
- Token bucket + at least one comparison algorithm, unit-tested (incl. the boundary-burst case).
- Reverse proxy with health-checked round-robin upstreams and graceful upstream-failure handling.
- Prometheus metrics + a Grafana dashboard.
- A k6 load test demonstrating the limit holding under 3× burst, written up with numbers.
- `go test -race` green in CI.

## Resume bullet (adapt once real numbers are in)
> Built a distributed API gateway in Go enforcing per-client rate limits via **atomic Redis Lua
> scripts** across horizontally-scaled, stateless instances; implemented and benchmarked token
> bucket, sliding-window, and fixed-window algorithms, and load-tested with k6 at 3× the limit —
> holding allowed throughput at the configured rate with flat p99 latency and zero limit-bypass
> across a multi-instance deployment.

## Interview talking points this project earns you
- Check-then-act races and how atomicity (Lua on single-threaded Redis) fixes them.
- Burst tolerance: why token bucket beats fixed window for real APIs.
- Centralized vs local-and-reconcile limiter state; fail-open vs fail-closed under a Redis
  partition (a CAP trade-off).
- Why averages lie and you report p95/p99.
