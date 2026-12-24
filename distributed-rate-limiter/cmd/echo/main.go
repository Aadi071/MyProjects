// Command echo is a tiny demo backend. It reports which instance served the
// request, so round-robin across backends is visible in the response body.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
)

func main() {
	instance := env("INSTANCE", "echo")
	listen := env("LISTEN", ":9001")

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "served by %s: %s %s\n", instance, r.Method, r.URL.Path)
	})

	log.Printf("echo backend %q listening on %s", instance, listen)
	if err := http.ListenAndServe(listen, mux); err != nil {
		log.Fatal(err)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
