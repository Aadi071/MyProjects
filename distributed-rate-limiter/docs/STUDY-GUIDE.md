# Project 02 — Distributed Rate Limiter & API Gateway

## Study Guide

This is the "learn it properly" companion to the build. Read a section, then build the
milestone that uses it (see `BUILD-PLAN.md`). The goal isn't to memorize — it's to be able
to explain, in an interview, *why* each choice was made and what breaks if you choose wrong.

The whole project answers one question: **how do you fairly limit how often each client can
call an API, when your gateway is running on many machines at once?** Every topic below is a
piece of that answer.

---

## Topic 1 — Rate-limiting algorithms

You need to decide, for each incoming request, "allow or reject?" There are four classic
algorithms, and the interview gold is knowing their trade-offs, not just one of them.

**Fixed window counter.** Keep a counter per client per time window (e.g. per minute). Key is
`client:minute`. Increment on each request; reject when it exceeds the limit; the key expires at
the window's end. Dead simple and cheap. The flaw is the **boundary burst**: a client can send
`N` requests at 11:00:59 and another `N` at 11:01:00 — `2N` in one second — because those land in
two different windows. Fine when precision doesn't matter.

**Sliding window log.** Store a timestamp for *every* request in a sorted set, and on each new
request drop entries older than "now − window" and count what remains. Perfectly accurate — no
boundary burst — but memory grows with request volume (you store one entry per request), so it's
expensive at scale.

**Sliding window counter.** The pragmatic favorite. Keep two fixed-window counters (current and
previous) and interpolate: `count = current + previous * (fraction of the window still overlapping)`.
Roughly as accurate as the log, but O(1) memory. This is what most production limiters (including
Cloudflare's) actually use.

**Token bucket.** Model a bucket that holds up to `B` tokens and refills at `R` tokens/second.
Each request removes one token; if the bucket is empty, reject. This is the one that allows
**controlled bursts** — a client who's been quiet accumulates tokens and can spend them in a
burst up to `B`, then is throttled to the steady rate `R`. Leaky bucket is its sibling (smooths
output to a constant rate instead of allowing bursts). Token bucket is usually what you want for
an API gateway because real traffic *is* bursty and you want to permit that within reason.

**What to be able to say:** "I implemented token bucket for burst tolerance and sliding-window
counter as a comparison; fixed window is simplest but has the boundary-burst flaw; sliding-window
log is exact but O(n) memory."

---

## Topic 2 — Redis atomic operations & Lua scripting

The counter has to live *outside* your gateway process, because you run many gateway instances
and they must share one view of "how many requests has this client made." Redis is the standard
choice: it's a fast, in-memory, single-threaded data store — and that single-threadedness is
exactly what makes it a good coordination point.

**The race condition you must avoid.** The naive flow is: `GET count` → check against limit →
`SET count+1`. Between the GET and the SET, another instance (or another goroutine) can do the
same, and now two requests both think they're under the limit. This is a classic check-then-act
race. Under burst load it lets clients exceed the limit.

**Fixing it.** Two levels:
- `INCR` is itself atomic, so `INCR` + compare is safer than GET/SET. But a token-bucket or
  sliding-window check is *multiple* operations (read tokens, compute refill, subtract, write
  back) — and those together must be atomic.
- **Lua scripts.** Redis runs a Lua script atomically: nothing else executes while it runs
  (single thread). So you send the whole "compute refill, check, decrement, return allow/deny"
  as one script via `EVAL`/`EVALSHA`. The entire decision is one indivisible Redis operation.
  This is the heart of a correct distributed limiter.

Also learn: `EXPIRE`/TTL (so counters clean themselves up), and `EVALSHA` (cache the script by
its SHA so you don't resend the source every call).

**What to be able to say:** "The allow/deny decision is a single atomic Lua script in Redis, so
even with many gateway instances hitting the same key concurrently, there's no check-then-act
race and the limit is never exceeded."

---

## Topic 3 — Go concurrency primitives

Go is the right language here because a gateway is inherently concurrent — thousands of requests
in flight — and Go's model makes that natural.

- **Goroutines**: extremely cheap threads (a few KB each). `go handleRequest(r)` runs it
  concurrently. Go's HTTP server already spawns a goroutine per request, so you're concurrent by
  default — which is exactly why the shared state (the counter) must be race-free.
- **Channels**: typed pipes for communicating between goroutines. The Go mantra is "don't
  communicate by sharing memory; share memory by communicating." Useful here for a metrics
  pipeline or a background token-refiller.
- **`sync` package**: `sync.Mutex` to guard in-process shared state; `sync.RWMutex` when reads
  vastly outnumber writes; `sync.Once` for one-time init; `atomic` for lock-free counters.
- **`context.Context`**: carries deadlines/cancellation through a request. When a client
  disconnects or a timeout fires, the context is cancelled and downstream work (the proxied call,
  the Redis call) can stop. Every network call in the gateway should take a context.
- **The race detector**: `go test -race` and `go run -race`. Run it religiously — it catches the
  exact check-then-act bugs this project is about.

**What to be able to say:** "Each request is a goroutine; per-instance shared state is guarded by
mutexes, cross-instance state by Redis; every outbound call carries a context for timeout and
cancellation; I verified with `-race`."

---

## Topic 4 — Reverse proxy internals

A gateway *sits in front of* your real backend(s): it receives the client's request, decides
whether to allow it, and if so forwards it to the backend and streams the response back. That
forwarding is a reverse proxy.

Go's standard library has `net/http/httputil.ReverseProxy`, which does the heavy lifting. Learn:
- `httputil.NewSingleHostReverseProxy(target)` for the simple case, and building a
  `ReverseProxy{Director: ...}` (or the newer `Rewrite` hook) yourself for control over how the
  outbound request is shaped.
- **Header handling**: setting `X-Forwarded-For` / `X-Forwarded-Host` so the backend knows the
  original client; stripping hop-by-hop headers.
- **`ModifyResponse`** to inspect/alter the backend's response, and **`ErrorHandler`** to return
  a clean 502 when the backend is down.
- **Middleware pattern**: in Go, `func(http.Handler) http.Handler`. Your rate limiter, auth, and
  metrics are each middleware that wrap the proxy handler. Order matters (rate-limit before you
  bother proxying).
- **Upstream selection / load balancing**: round-robin or least-connections across multiple
  backends, plus **health checks** so you don't route to a dead one.

**What to be able to say:** "The gateway is a chain of middleware — metrics → rate limit → proxy
— built on `httputil.ReverseProxy`, with forwarded headers, an error handler for upstream
failures, and round-robin across health-checked backends."

---

## Topic 5 — Distributed state consistency

This is the topic that makes it a *distributed* systems project and the one interviewers probe.

The core tension: you run N gateway instances behind a load balancer for throughput and
availability, but the rate limit is a *global* property of a client. Instance A doesn't know what
instance B has already allowed. Options on a spectrum:

- **Centralized counter in Redis (this project's approach).** Every instance reads/writes the
  same Redis key via the atomic Lua script. Simple and correct; the trade-off is that Redis is a
  dependency on every request (latency + a potential single point of failure) — mitigated with
  Redis replication/cluster and short timeouts.
- **Local counters + reconciliation.** Each instance limits locally and periodically syncs.
  Lower latency, but only *approximately* correct and much more complex — good to mention as the
  scale-up path.
- **What happens when Redis is unavailable?** You must choose a policy: **fail-open** (allow
  traffic — favors availability, risks overload) or **fail-closed** (reject — favors protection,
  risks an outage). Knowing you have to make this choice, and why, is the senior-level signal.

Related ideas worth a sentence each: consistent hashing (if you ever shard clients across Redis
nodes), and the CAP framing (you're choosing consistency of the limit vs availability under a
Redis partition).

**What to be able to say:** "State is centralized in Redis so all instances agree; the decision
is atomic; and I made an explicit fail-open vs fail-closed choice for Redis outages, with a short
timeout so a slow Redis doesn't stall the gateway."

---

## Topic 6 — Prometheus metrics & Grafana

A gateway you can't observe is a liability. You want to *see* the limiter working under load.

- **Prometheus model**: your app exposes a `/metrics` HTTP endpoint in a text format; Prometheus
  *scrapes* it on an interval and stores time series. Pull, not push.
- **Metric types**: **Counter** (monotonic — total requests, total rejected), **Gauge** (up/down
  — in-flight requests, current tokens), **Histogram** (distribution — request latency, so you
  can compute p50/p95/p99). Learn when to use each; latency is the classic histogram.
- **Labels**: dimensions like `route`, `method`, `status`, `decision="allow|deny"`. Powerful but
  beware high-cardinality labels (never label by client IP — it explodes the series count).
- **Go client**: `prometheus/client_golang` — register metrics, wrap the handler, expose
  `promhttp.Handler()` at `/metrics`.
- **Grafana**: dashboards over Prometheus using **PromQL** (e.g. `rate(requests_total[1m])`,
  rejection ratio, p99 latency). This is what turns "the limiter works" into a screenshot for
  your README.

**What to be able to say:** "I instrument request rate, rejection ratio, and latency histograms
with labeled Prometheus metrics, and built a Grafana dashboard showing the limiter clamping a
burst in real time."

---

## Topic 7 — Load testing methodology

The proof of the whole project is a graph showing the limiter holding the line under a burst.

- **Tools**: **k6** (write the scenario in JavaScript, great output, the modern default) or
  **Vegeta** (Go, dead simple constant-rate attacks). Either is fine; k6 reads nicer in a README.
- **Design the experiment**: pick a limit (say 100 req/s per client), then drive traffic *above*
  it (e.g. 300 req/s) and confirm ~100 get 200s and the rest get 429s. Test a burst from a quiet
  client (token bucket should let the burst through up to bucket size, then throttle).
- **Reading the report**: focus on **throughput** (req/s actually served), **latency
  percentiles** (p95/p99 — averages lie), **error/status breakdown** (how many 429s vs 200s vs
  502s), and whether latency stayed flat as load climbed (a good limiter rejects cheaply instead
  of collapsing).
- **The HTTP semantics**: return **429 Too Many Requests** with a **`Retry-After`** header and
  ideally `X-RateLimit-Limit` / `X-RateLimit-Remaining` so well-behaved clients back off.

**What to be able to say:** "I load-tested with k6 at 3× the limit and verified allowed traffic
held at the configured rate while excess got 429s with `Retry-After`; p99 latency stayed flat,
showing rejections were cheap."

---

## How the topics fit together (one paragraph)

A client hits your **reverse proxy** (T4), running as one of many **Go** (T3) instances. Before
forwarding, a rate-limit middleware runs a **token-bucket algorithm** (T1) implemented as an
**atomic Redis Lua script** (T2) so all instances share **one consistent view** of the client's
usage (T5). Allowed requests are proxied to a healthy backend; excess requests get a 429. Every
decision emits **Prometheus metrics** (T6), and you **load-test** the whole thing to produce the
graph that proves it works (T7). That's the project.
