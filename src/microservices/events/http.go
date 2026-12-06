package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type event struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

type eventResponse struct {
	Status    string `json:"status"`
	Partition int32  `json:"partition"`
	Offset    int64  `json:"offset"`
	Event     event  `json:"event"`
}

type publishFunc func(topic, key string, value []byte) (int32, int64, error)
type api struct {
	publish publishFunc
	health  func() error
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (a api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/events/health" || r.URL.Path == "/health" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, 405, "method not allowed")
			return
		}
		if err := a.health(); err != nil {
			writeJSON(w, 503, map[string]bool{"status": false})
			return
		}
		writeJSON(w, 200, map[string]bool{"status": true})
		return
	}
	kind := strings.TrimPrefix(r.URL.Path, "/api/events/")
	if r.URL.Path != "/api/events/"+kind || (kind != "movie" && kind != "user" && kind != "payment") {
		writeError(w, 404, "not found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, 405, "method not allowed")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	var payload json.RawMessage
	if err := decoder.Decode(&payload); err != nil {
		writeError(w, 400, "invalid JSON body (maximum 1 MiB)")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeError(w, 400, "body must contain one JSON object")
		return
	}
	key, err := validatePayload(kind, payload)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		writeError(w, 500, "cannot generate event ID")
		return
	}
	e := event{ID: hex.EncodeToString(id[:]), Type: kind, Timestamp: time.Now().UTC(), Payload: payload}
	value, err := json.Marshal(e)
	if err != nil {
		writeError(w, 500, "cannot encode event")
		return
	}
	topic := kind + "-events"
	partition, offset, err := a.publish(topic, key, value)
	if err != nil {
		log.Printf("publish_failed event_id=%s topic=%s error=%q", e.ID, topic, err)
		writeError(w, 500, "Kafka did not acknowledge the event")
		return
	}
	log.Printf("published event_id=%s topic=%s partition=%d offset=%d", e.ID, topic, partition, offset)
	writeJSON(w, 201, eventResponse{Status: "success", Partition: partition, Offset: offset, Event: e})
}

func validatePayload(kind string, raw json.RawMessage) (string, error) {
	invalid := fmt.Errorf("invalid %s event: check required fields and their types in api-specification.yaml", kind)
	switch kind {
	case "movie":
		var p struct {
			MovieID     int      `json:"movie_id"`
			Title       string   `json:"title"`
			Action      string   `json:"action"`
			UserID      int      `json:"user_id"`
			Rating      *float64 `json:"rating"`
			Genres      []string `json:"genres"`
			Description string   `json:"description"`
		}
		if json.Unmarshal(raw, &p) != nil || p.MovieID <= 0 || strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Action) == "" || p.UserID < 0 || (p.Rating != nil && (*p.Rating < 0 || *p.Rating > 10)) {
			return "", invalid
		}
		return strconv.Itoa(p.MovieID), nil
	case "user":
		var p struct {
			UserID    int       `json:"user_id"`
			Action    string    `json:"action"`
			Timestamp time.Time `json:"timestamp"`
			Username  string    `json:"username"`
			Email     string    `json:"email"`
		}
		if json.Unmarshal(raw, &p) != nil || p.UserID <= 0 || strings.TrimSpace(p.Action) == "" || p.Timestamp.IsZero() {
			return "", invalid
		}
		return strconv.Itoa(p.UserID), nil
	case "payment":
		var p struct {
			PaymentID  int       `json:"payment_id"`
			UserID     int       `json:"user_id"`
			Amount     *float64  `json:"amount"`
			Status     string    `json:"status"`
			Timestamp  time.Time `json:"timestamp"`
			MethodType string    `json:"method_type"`
		}
		if json.Unmarshal(raw, &p) != nil || p.PaymentID <= 0 || p.UserID <= 0 || p.Amount == nil || *p.Amount < 0 || strings.TrimSpace(p.Status) == "" || p.Timestamp.IsZero() {
			return "", invalid
		}
		return strconv.Itoa(p.PaymentID), nil
	}
	return "", invalid
}
