// Package ingestion is the log ingestion service.
//
// Flow (event-based):
//
//	SDK --POST /logs--> validate --> buffered channel --> worker goroutine --> DB
//
// The HTTP handler returns 202 immediately after enqueuing, so ingestion stays
// fast and decoupled from database writes. A worker drains the channel.
package ingestion

import (
	"embed"
	"encoding/json"
	"log"
	"net/http"
)

//go:embed web
var webFS embed.FS

// Server wires the store, the event queue, and the HTTP handlers together.
type Server struct {
	store *Store
	queue chan LogPayload
}

func NewServer(store *Store) *Server {
	s := &Server{store: store, queue: make(chan LogPayload, 1000)}
	go s.worker() // start draining events
	return s
}

// worker consumes queued events and writes them to the database.
func (s *Server) worker() {
	for p := range s.queue {
		if err := s.store.ProcessLog(p); err != nil {
			log.Printf("[ingestion] failed to store event %s: %v", p.EventID, err)
		}
	}
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("POST /logs", s.ingest)
	mux.HandleFunc("GET /stats", s.stats)
	mux.HandleFunc("GET /dashboard", s.dashboard)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"queue_depth": len(s.queue),
	})
}

func (s *Server) ingest(w http.ResponseWriter, r *http.Request) {
	var p LogPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid payload"})
		return
	}
	if p.EventID == "" || p.SessionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "event_id and session_id are required"})
		return
	}
	s.queue <- p // enqueue and return fast
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "event_id": p.EventID})
}

func (s *Server) stats(w http.ResponseWriter, _ *http.Request) {
	data, err := s.store.Stats()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) dashboard(w http.ResponseWriter, _ *http.Request) {
	page, err := webFS.ReadFile("web/dashboard.html")
	if err != nil {
		http.Error(w, "dashboard not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}
