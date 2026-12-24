// Package config loads gateway settings from the environment so the same binary
// runs unchanged locally, in Docker, or across many instances.
package config

import (
	"os"
	"strings"
	"time"
)

type Config struct {
	Listen         string        // address the gateway listens on, e.g. ":8080"
	Backends       []string      // upstream base URLs to proxy to (round-robin)
	HealthPath     string        // path probed on each backend for health
	HealthInterval time.Duration // how often to re-probe
	HealthTimeout  time.Duration // per-probe timeout
}

func FromEnv() Config {
	return Config{
		Listen:         env("LISTEN", ":8080"),
		Backends:       splitList(env("BACKENDS", "http://localhost:9001,http://localhost:9002")),
		HealthPath:     env("HEALTH_PATH", "/healthz"),
		HealthInterval: envDur("HEALTH_INTERVAL", 5*time.Second),
		HealthTimeout:  envDur("HEALTH_TIMEOUT", 2*time.Second),
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func envDur(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
