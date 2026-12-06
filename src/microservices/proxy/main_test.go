package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func testGateway(t *testing.T) *gateway {
	t.Helper()
	makeUpstream := func(name string) *url.URL {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Test-Path", r.URL.RequestURI())
			w.Header().Set("X-Test-Method", r.Method)
			w.Header().Set("X-Test-Token", r.Header.Get("X-Token"))
			w.WriteHeader(http.StatusCreated)
			if len(body) > 0 {
				_, _ = w.Write(body)
			} else {
				_, _ = io.WriteString(w, name)
			}
		}))
		t.Cleanup(s.Close)
		u, _ := url.Parse(s.URL)
		return u
	}
	return newGateway(config{monolith: makeUpstream("monolith"), movies: makeUpstream("movies"), events: makeUpstream("events"), gradual: true, percent: 50, writeBackend: "monolith"})
}

func TestRouting(t *testing.T) {
	g := testGateway(t)
	for _, tt := range []struct {
		name, method, path string
		gradual            bool
		percent, bucket    int
		writer, want       string
	}{
		{"zero", "GET", "/api/movies?id=7", true, 0, 0, "monolith", "monolith"},
		{"hundred", "GET", "/api/movies", true, 100, 99, "monolith", "movies"},
		{"below threshold", "GET", "/api/movies", true, 50, 49, "monolith", "movies"},
		{"at threshold", "GET", "/api/movies", true, 50, 50, "monolith", "monolith"},
		{"disabled gradual", "GET", "/api/movies", false, 0, 99, "monolith", "movies"},
		{"write owner", "POST", "/api/movies", true, 100, 0, "monolith", "monolith"},
		{"new write owner", "POST", "/api/movies", true, 0, 99, "movies", "movies"},
		{"movie health", "GET", "/api/movies/health", true, 0, 99, "monolith", "movies"},
		{"events", "POST", "/api/events/movie", true, 0, 99, "monolith", "events"},
		{"users", "GET", "/api/users", false, 100, 0, "monolith", "monolith"},
		{"path boundary", "GET", "/api/movies-extra", false, 100, 0, "monolith", "monolith"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g.config.gradual, g.config.percent, g.config.writeBackend = tt.gradual, tt.percent, tt.writer
			g.pick = func(int) int { return tt.bucket }
			w := httptest.NewRecorder()
			g.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
			if w.Code != 201 || w.Header().Get("X-Backend") != tt.want || w.Body.String() != tt.want {
				t.Fatalf("status=%d backend=%s body=%s", w.Code, w.Header().Get("X-Backend"), w.Body)
			}
		})
	}
}

func TestProxyPreservesRequestAndResponse(t *testing.T) {
	g := testGateway(t)
	body := `{"title":"A movie","rating":8.5}`
	r := httptest.NewRequest("POST", "/api/movies?id=7&name=a%20b", strings.NewReader(body))
	r.Header.Set("X-Token", "test-token")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 201 || w.Body.String() != body || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("X-Test-Path") != r.URL.RequestURI() || w.Header().Get("X-Test-Method") != "POST" || w.Header().Get("X-Test-Token") != "test-token" {
		t.Fatalf("request or response changed: %v %s", w.Result(), w.Body)
	}
}

func TestUnavailableUpstreamAndHealth(t *testing.T) {
	g := testGateway(t)
	s := httptest.NewServer(http.NotFoundHandler())
	u, _ := url.Parse(s.URL)
	s.Close()
	g.config.monolith = u
	g.config.percent = 0
	g = newGateway(g.config)
	for path, code := range map[string]int{"/api/movies": 502, "/health": 200} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d", path, w.Code, code)
		}
	}
}

func TestRejectInvalidConfig(t *testing.T) {
	for key, values := range map[string][]string{"PORT": {"0", "bad"}, "MOVIES_MIGRATION_PERCENT": {"-1", "101", "NaN"}, "GRADUAL_MIGRATION": {"maybe"}, "MONOLITH_URL": {"file:///tmp", "http://"}, "MOVIES_WRITE_BACKEND": {"random"}} {
		for _, value := range values {
			t.Run(key+"="+value, func(t *testing.T) {
				t.Setenv(key, value)
				if _, err := loadConfig(); err == nil {
					t.Fatal("accepted invalid config")
				}
			})
		}
	}
}
