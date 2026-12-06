package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublishContract(t *testing.T) {
	for _, tt := range []struct{ kind, key, payload string }{
		{"movie", "7", `{"movie_id":7,"title":"Arrival","action":"viewed","user_id":2}`},
		{"user", "2", `{"user_id":2,"action":"logged_in","timestamp":"2026-12-06T12:00:00Z"}`},
		{"payment", "3", `{"payment_id":3,"user_id":2,"amount":9.99,"status":"completed","timestamp":"2026-12-06T12:00:00Z"}`},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			var published event
			a := api{publish: func(topic, key string, value []byte) (int32, int64, error) {
				if topic != tt.kind+"-events" || key != tt.key {
					t.Fatalf("wrong destination: %s %s", topic, key)
				}
				if err := json.Unmarshal(value, &published); err != nil {
					t.Fatal(err)
				}
				return 2, 123, nil
			}}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, httptest.NewRequest("POST", "/api/events/"+tt.kind, strings.NewReader(tt.payload)))
			var got eventResponse
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if w.Code != 201 || got.Status != "success" || got.Partition != 2 || got.Offset != 123 || got.Event.ID == "" || got.Event.ID != published.ID || got.Event.Timestamp.IsZero() || got.Event.Type != tt.kind || string(published.Payload) != tt.payload {
				t.Fatalf("invalid response: %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestInvalidEventsDoNotReachKafka(t *testing.T) {
	a := api{publish: func(string, string, []byte) (int32, int64, error) {
		t.Fatal("invalid event reached Kafka")
		return 0, 0, nil
	}}
	for _, tt := range []struct{ kind, payload string }{
		{"movie", `{}`}, {"movie", `null`}, {"movie", `[]`}, {"movie", `{`},
		{"movie", `{"movie_id":7,"title":"A","action":"viewed"} {}`},
		{"movie", `{"movie_id":"7","title":"A","action":"viewed"}`},
		{"movie", `{"movie_id":7,"title":"A","action":"rated","rating":11}`},
		{"user", `{"user_id":2,"action":"login"}`},
		{"user", `{"user_id":2,"action":"login","timestamp":"yesterday"}`},
		{"payment", `{"payment_id":1,"user_id":2,"status":"completed","timestamp":"2026-12-06T12:00:00Z"}`},
		{"movie", strings.Repeat(" ", 1<<20) + `{}`},
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest("POST", "/api/events/"+tt.kind, strings.NewReader(tt.payload)))
		if w.Code != 400 {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	}
}

func TestKafkaFailureDoesNotReturnSuccess(t *testing.T) {
	a := api{publish: func(string, string, []byte) (int32, int64, error) { return 0, 0, errors.New("broker offline") }, health: func() error { return errors.New("broker offline") }}
	for _, tt := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/events/movie", `{"movie_id":1,"title":"A","action":"viewed"}`, 500},
		{"GET", "/api/events/health", "", 503},
		{"GET", "/api/events/movie", "", 405},
		{"POST", "/api/events/unknown", `{}`, 404},
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
		if w.Code != tt.status {
			t.Fatalf("%s: got %d, want %d", tt.path, w.Code, tt.status)
		}
	}
}
