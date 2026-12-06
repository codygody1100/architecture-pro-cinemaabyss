package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type config struct {
	port, writeBackend       string
	monolith, movies, events *url.URL
	gradual                  bool
	percent                  int
}

func env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func loadConfig() (config, error) {
	c := config{port: env("PORT", "8000"), writeBackend: env("MOVIES_WRITE_BACKEND", "monolith")}
	port, err := strconv.Atoi(c.port)
	if err != nil || port < 1 || port > 65535 {
		return c, fmt.Errorf("PORT must be between 1 and 65535")
	}
	c.gradual, err = strconv.ParseBool(env("GRADUAL_MIGRATION", "true"))
	if err != nil {
		return c, fmt.Errorf("GRADUAL_MIGRATION: %w", err)
	}
	c.percent, err = strconv.Atoi(env("MOVIES_MIGRATION_PERCENT", "0"))
	if err != nil || c.percent < 0 || c.percent > 100 {
		return c, fmt.Errorf("MOVIES_MIGRATION_PERCENT must be between 0 and 100")
	}
	if c.writeBackend != "monolith" && c.writeBackend != "movies" {
		return c, fmt.Errorf("MOVIES_WRITE_BACKEND must be monolith or movies")
	}
	for _, target := range []struct {
		key, fallback string
		dest          **url.URL
	}{
		{"MONOLITH_URL", "http://localhost:8080", &c.monolith},
		{"MOVIES_SERVICE_URL", "http://localhost:8081", &c.movies},
		{"EVENTS_SERVICE_URL", "http://localhost:8082", &c.events},
	} {
		u, err := url.Parse(env(target.key, target.fallback))
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return c, fmt.Errorf("%s must be an HTTP(S) URL without credentials, query or fragment", target.key)
		}
		*target.dest = u
	}
	return c, nil
}

type gateway struct {
	config    config
	upstreams map[string]*httputil.ReverseProxy
	pick      func(int) int
}

func newGateway(c config) *gateway {
	g := &gateway{config: c, upstreams: make(map[string]*httputil.ReverseProxy), pick: rand.IntN}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 25 * time.Second
	transport.MaxIdleConnsPerHost = 32
	for name, target := range map[string]*url.URL{"monolith": c.monolith, "movies": c.movies, "events": c.events} {
		g.upstreams[name] = &httputil.ReverseProxy{
			Rewrite:        func(r *httputil.ProxyRequest) { r.SetURL(target); r.SetXForwarded() },
			Transport:      transport,
			ModifyResponse: func(r *http.Response) error { r.Header.Set("X-Backend", name); return nil },
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				status := http.StatusBadGateway
				if errors.Is(err, context.DeadlineExceeded) {
					status = http.StatusGatewayTimeout
				}
				log.Printf("proxy_error backend=%s method=%s path=%s error=%q", name, r.Method, r.URL.Path, err)
				http.Error(w, http.StatusText(status), status)
			},
		}
	}
	return g
}

func inDomain(path, prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }

func (g *gateway) backend(r *http.Request) string {
	if inDomain(r.URL.Path, "/api/events") {
		return "events"
	}
	if r.URL.Path == "/api/movies/health" {
		return "movies"
	}
	if inDomain(r.URL.Path, "/api/movies") {
		// Writes always have a single owner, independently of read migration.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			return g.config.writeBackend
		}
		// Disabling gradual migration completes the read migration (README contract).
		if !g.config.gradual || g.config.percent == 100 || (g.config.percent > 0 && g.pick(100) < g.config.percent) {
			return "movies"
		}
	}
	return "monolith"
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "Strangler Fig Proxy is healthy")
		return
	}
	backend := g.backend(r)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	g.upstreams[backend].ServeHTTP(w, r.WithContext(ctx))
	log.Printf("route method=%s path=%s backend=%s", r.Method, r.URL.Path, backend)
}

func main() {
	c, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: ":" + c.port, Handler: newGateway(c), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
			_ = srv.Close()
		}
		close(done)
	}()
	log.Printf("proxy port=%s gradual=%t percent=%d write_backend=%s", c.port, c.gradual, c.percent, c.writeBackend)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-done
}
