// Package chatbot is the chat API + UI host.
//
// It serves the UI, handles chat (streaming + non-streaming) through the
// auto-instrumenting SDK, and stores/serves conversations from its own
// database (list / open / cancel).
package chatbot

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"inference/internal/sdk"
	"inference/internal/util"
)

//go:embed web
var webFS embed.FS

var systemPrompt = sdk.Message{Role: "system", Content: "You are a helpful, concise assistant."}

type Server struct {
	cfg    Config
	ctx    *ContextStore
	store  *Store
	modelCatalog []modelOption // built once at startup from the providers
}

func NewServer(cfg Config, store *Store) *Server {
	s := &Server{cfg: cfg, ctx: NewContextStore(12), store: store}
	s.modelCatalog = buildModelCatalog(cfg)
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /api/providers", s.providers)
	mux.HandleFunc("GET /api/models", s.models)
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("POST /api/chat", s.chat)
	mux.HandleFunc("POST /api/chat/stream", s.chatStream)
	mux.HandleFunc("GET /api/conversations", s.listConversations)
	mux.HandleFunc("GET /api/conversations/{id}", s.getConversation)
	mux.HandleFunc("POST /api/conversations/{id}/cancel", s.cancelConversation)

	static, _ := fs.Sub(webFS, "web")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))
	mux.HandleFunc("GET /{$}", s.index)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type chatRequest struct {
	SessionID string `json:"session_id"`
	Message   string `json:"message"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
}

func (s *Server) makeClient(provider, model string) (*sdk.Client, error) {
	if provider == "" {
		provider = s.cfg.DefaultProvider
	}
	if model == "" {
		model = s.cfg.DefaultModel
	}
	return sdk.NewClient(provider, model, s.cfg.KeyFor(provider), s.cfg.IngestionURL)
}

// hydrate reloads prior messages from the conversations DB into local context.
func (s *Server) hydrate(sessionID string) {
	if s.ctx.Has(sessionID) {
		return
	}
	detail, err := s.store.GetConversation(sessionID)
	if err != nil || detail == nil {
		return
	}
	messages := make([]sdk.Message, 0, len(detail.Messages))
	for _, m := range detail.Messages {
		messages = append(messages, sdk.Message{Role: m.Role, Content: m.Content})
	}
	s.ctx.Set(sessionID, messages)
}

// ---- handlers ----

func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "index not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// config exposes UI settings that depend on the deployment environment.
func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"dashboard_url": s.cfg.DashboardURL})
}

func (s *Server) providers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":        sdk.AvailableProviders(),
		"default_provider": s.cfg.DefaultProvider,
		"default_model":    s.cfg.DefaultModel,
	})
}

// modelOption is one selectable entry in the UI's model dropdown.
type modelOption struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Label    string `json:"label"`
}

// buildModelCatalog asks each configured provider (once, at startup) for its
// available models and returns the combined dropdown list. Providers without a
// key are skipped; the configured default is always included.
func buildModelCatalog(cfg Config) []modelOption {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out := []modelOption{}
	for _, name := range sdk.AvailableProviders() {
		key := cfg.KeyFor(name)
		if name != "mock" && key == "" {
			continue // no credentials -> can't list models
		}
		provider, err := sdk.GetProvider(name, key)
		if err != nil {
			continue
		}
		models, err := provider.Models(ctx)
		if err != nil {
			log.Printf("[models] skipping %s: %v", name, err)
			continue
		}
		for _, m := range models {
			out = append(out, modelOption{Provider: name, Model: m, Label: name + " · " + m})
		}
	}

	// Guarantee the configured default is selectable even if its provider has no
	// key or the API didn't return it.
	if !containsModel(out, cfg.DefaultProvider, cfg.DefaultModel) {
		out = append([]modelOption{{
			Provider: cfg.DefaultProvider,
			Model:    cfg.DefaultModel,
			Label:    cfg.DefaultProvider + " · " + cfg.DefaultModel,
		}}, out...)
	}
	log.Printf("[models] catalog has %d model(s)", len(out))
	return out
}

func containsModel(list []modelOption, provider, model string) bool {
	for _, m := range list {
		if m.Provider == provider && m.Model == model {
			return true
		}
	}
	return false
}

// models returns the catalog built at startup, plus the configured default.
func (s *Server) models(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"models": s.modelCatalog,
		"default": map[string]string{
			"provider": s.cfg.DefaultProvider,
			"model":    s.cfg.DefaultModel,
		},
	})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	var body chatRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Message == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message is required"})
		return
	}
	sessionID := body.SessionID
	if sessionID == "" {
		sessionID = util.UUID()
	}

	s.hydrate(sessionID)
	history := s.ctx.Get(sessionID)
	messages := append([]sdk.Message{systemPrompt}, history...)
	messages = append(messages, sdk.Message{Role: "user", Content: body.Message})

	client, err := s.makeClient(body.Provider, body.Model)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	reply, log, err := client.Chat(r.Context(), sessionID, messages)
	if err != nil {
		// Persist the user's turn so the conversation still appears in the list.
		_ = s.store.SaveTurn(sessionID, body.Message, "", "error")
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "session_id": sessionID})
		return
	}
	s.ctx.Append(sessionID, "user", body.Message)
	s.ctx.Append(sessionID, "assistant", reply)
	_ = s.store.SaveTurn(sessionID, body.Message, reply, "success")

	writeJSON(w, http.StatusOK, map[string]any{
		"session_id": sessionID,
		"reply":      reply,
		"log": map[string]any{
			"provider":     log.Provider,
			"model":        log.Model,
			"latency_ms":   log.LatencyMS,
			"total_tokens": log.TotalTokens,
		},
	})
}

func (s *Server) chatStream(w http.ResponseWriter, r *http.Request) {
	var body chatRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Message == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message is required"})
		return
	}
	sessionID := body.SessionID
	if sessionID == "" {
		sessionID = util.UUID()
	}

	s.hydrate(sessionID)
	history := s.ctx.Get(sessionID)
	messages := append([]sdk.Message{systemPrompt}, history...)
	messages = append(messages, sdk.Message{Role: "user", Content: body.Message})

	client, err := s.makeClient(body.Provider, body.Model)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func(v any) {
		raw, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", raw)
		flusher.Flush()
	}
	send(map[string]any{"type": "meta", "session_id": sessionID})

	// r.Context() is cancelled when the client aborts the request, which stops
	// the provider stream server-side.
	ctx := r.Context()
	out := make(chan string)
	var full strings.Builder
	go func() {
		client.Stream(ctx, sessionID, messages, out)
		close(out)
	}()
	for chunk := range out {
		full.WriteString(chunk)
		send(map[string]any{"type": "token", "content": chunk})
	}

	// If the client cancelled, discard the partial turn: nothing is appended to
	// context or persisted, so Resume can cleanly restart the same request.
	if ctx.Err() != nil {
		return
	}
	s.ctx.Append(sessionID, "user", body.Message)
	s.ctx.Append(sessionID, "assistant", full.String())
	_ = s.store.SaveTurn(sessionID, body.Message, full.String(), "success")
	send(map[string]any{"type": "done"})
}

func (s *Server) listConversations(w http.ResponseWriter, _ *http.Request) {
	items, err := s.store.ListConversations()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversations": items})
}

func (s *Server) getConversation(w http.ResponseWriter, r *http.Request) {
	detail, err := s.store.GetConversation(r.PathValue("id"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if detail == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) cancelConversation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.ctx.Drop(id) // forget local context too
	ok, err := s.store.CancelConversation(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id, "status": "cancelled"})
}
