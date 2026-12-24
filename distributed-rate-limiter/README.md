# Distributed Rate Limiter & API Gateway

A horizontally-scalable API gateway in **Go** that enforces per-client rate limits across
many stateless instances, backed by **atomic Redis Lua** so the limit stays globally correct.

> Portfolio Project 02. See [`docs/STUDY-GUIDE.md`](docs/STUDY-GUIDE.md) for the concepts and
> [`docs/BUILD-PLAN.md`](docs/BUILD-PLAN.md) for the phased plan.

## Status
- [x] **Phase 0-1** — reverse proxy + middleware chain + health-checked round-robin upstreams
- [ ] Phase 2 — in-memory rate-limit algorithms (token bucket, fixed/sliding window)
- [ ] Phase 3 — distributed limiter via Redis + atomic Lua (multi-instance correctness)
- [ ] Phase 4 — Prometheus metrics + Grafana dashboard
- [ ] Phase 5 — k6 load test proving the limit holds under 3× burst
- [ ] Phase 6 — polish: per-route limits, CI, hardening

## Layout
```
cmd/gateway/     gateway entrypoint (proxy + middleware chain)
cmd/echo/        tiny demo backend (reports which instance served)
internal/proxy/  upstream pool: round-robin over health-checked backends
internal/middleware/  Chain, Recover, Logger (rate limiter slots in here later)
internal/config/ env-driven config
deploy/          Dockerfile + docker-compose
loadtest/        k6 scripts (Phase 5)
```

## Run it

**With Go (two backends + gateway locally):**
```bash
# terminal 1 + 2 — backends
INSTANCE=backend-1 LISTEN=:9001 go run ./cmd/echo
INSTANCE=backend-2 LISTEN=:9002 go run ./cmd/echo
# terminal 3 — gateway
BACKENDS=http://localhost:9001,http://localhost:9002 go run ./cmd/gateway
# terminal 4
curl localhost:8080/        # alternates: served by backend-1 / backend-2
```

**With Docker:**
```bash
cd deploy && docker compose up --build
curl localhost:8080/
docker compose stop backend1   # gateway detects it unhealthy and routes only to backend2
```

## Config (env)
| Var | Default | Meaning |
|-----|---------|---------|
| `LISTEN` | `:8080` | gateway listen address |
| `BACKENDS` | `http://localhost:9001,http://localhost:9002` | comma-separated upstreams |
| `HEALTH_PATH` | `/healthz` | probed path |
| `HEALTH_INTERVAL` | `5s` | probe cadence |
| `HEALTH_TIMEOUT` | `2s` | per-probe timeout |

## Verify (once toolchain is available)
```bash
go vet ./...
go build ./...
go test -race ./...
```
