// Package proxy is the gateway's reverse-proxy core: a pool of upstream backends
// with health-checked, round-robin selection over only the healthy ones.
package proxy

import (
	"context"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"time"
)

// Upstream is one backend target plus a lock-free health flag.
type Upstream struct {
	URL     *url.URL
	proxy   *httputil.ReverseProxy
	healthy atomic.Bool
}

// Pool holds the upstreams and a round-robin cursor.
type Pool struct {
	ups  []*Upstream
	next atomic.Uint64
}

// NewPool builds a proxy for each target. errorHandler is invoked when an
// upstream call fails (so callers can return a clean 502).
func NewPool(targets []string, errorHandler func(http.ResponseWriter, *http.Request, error)) (*Pool, error) {
	p := &Pool{}
	for _, t := range targets {
		u, err := url.Parse(t)
		if err != nil {
			return nil, err
		}
		rp := httputil.NewSingleHostReverseProxy(u)
		orig := rp.Director
		rp.Director = func(r *http.Request) {
			orig(r) // sets scheme/host and appends X-Forwarded-For
			r.Header.Set("X-Forwarded-Host", r.Host)
			r.Header.Set("X-Gateway", "distributed-rate-limiter")
		}
		if errorHandler != nil {
			rp.ErrorHandler = errorHandler
		}
		up := &Upstream{URL: u, proxy: rp}
		up.healthy.Store(true) // optimistic until the first probe runs
		p.ups = append(p.ups, up)
	}
	return p, nil
}

// Next returns the next healthy upstream in round-robin order, or nil if none
// are healthy.
func (p *Pool) Next() *Upstream {
	n := len(p.ups)
	if n == 0 {
		return nil
	}
	start := int(p.next.Add(1))
	for i := 0; i < n; i++ {
		up := p.ups[(start+i)%n]
		if up.healthy.Load() {
			return up
		}
	}
	return nil
}

// ServeHTTP forwards the request to a healthy upstream.
func (p *Pool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	up := p.Next()
	if up == nil {
		http.Error(w, "no healthy upstreams", http.StatusBadGateway)
		return
	}
	up.proxy.ServeHTTP(w, r)
}

// StartHealthChecks probes each upstream immediately, then on an interval until
// ctx is cancelled. Health transitions are logged.
func (p *Pool) StartHealthChecks(ctx context.Context, path string, interval, timeout time.Duration) {
	client := &http.Client{Timeout: timeout}
	run := func() {
		for _, up := range p.ups {
			ok := probe(ctx, client, up.URL.String()+path)
			if was := up.healthy.Swap(ok); was != ok {
				log.Printf("upstream %s health %v -> %v", up.URL, was, ok)
			}
		}
	}
	run()
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				run()
			}
		}
	}()
}

func probe(ctx context.Context, c *http.Client, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}
