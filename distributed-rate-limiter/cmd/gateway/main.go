// Command gateway is the API gateway: it proxies incoming requests to a pool of
// health-checked backends through a middleware chain. Phases 2-3 add the rate
// limiter into that chain; the wiring here does not change when they do.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/Aadi071/distributed-rate-limiter/internal/config"
	"github.com/Aadi071/distributed-rate-limiter/internal/middleware"
	"github.com/Aadi071/distributed-rate-limiter/internal/proxy"
)

func main() {
	cfg := config.FromEnv()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := proxy.NewPool(cfg.Backends, func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("upstream error for %s: %v", r.URL.Path, err)
		http.Error(w, "bad gateway", http.StatusBadGateway)
	})
	if err != nil {
		log.Fatalf("build pool: %v", err)
	}
	pool.StartHealthChecks(ctx, cfg.HealthPath, cfg.HealthInterval, cfg.HealthTimeout)

	// First listed = outermost. Rate limiting (Phase 2/3) slots between Logger
	// and the proxy so rejected requests never reach a backend.
	handler := middleware.Chain(pool,
		middleware.Recover,
		middleware.Logger,
		// middleware.RateLimit(limiter)  // <- Phase 2/3
	)

	srv := &http.Server{
		Addr:         cfg.Listen,
		Handler:      handler,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	go func() {
		log.Printf("gateway listening on %s -> %v", cfg.Listen, cfg.Backends)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down, draining in-flight requests…")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
