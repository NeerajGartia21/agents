package ingestion

import (
	"sync"

	"inference/internal/dbdriver"
	"inference/internal/util"
)

// Store persists inference logs ONLY. Conversations and messages are owned by
// the chatbot service and stored in its own database.
type Store struct {
	logs *dbdriver.DB
	mu   sync.Mutex // serialise writes (keeps SQLite happy)
}

// OpenStore opens the logs database.
//
// No migrations are run; the schema is expected to already exist
// (see deploy/schema/logs.sql). The database is chosen via LOGS_DATABASE_URL
// and defaults to a local SQLite file.
func OpenStore() (*Store, error) {
	logs, err := dbdriver.Open("LOGS_DATABASE_URL", "sqlite:///./logs.db")
	if err != nil {
		return nil, err
	}
	return &Store{logs: logs}, nil
}

// ProcessLog stores one inference log. Idempotent via event_id, so a retried
// event is never stored twice.
func (s *Store) ProcessLog(p LogPayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.logs.InsertIgnore(`INSERT INTO inference_logs
		(event_id,conversation_id,provider,model,status,error,latency_ms,
		 prompt_tokens,completion_tokens,total_tokens,request_ts,response_ts,
		 input_preview,output_preview,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.EventID, p.SessionID, p.Provider, p.Model, p.Status, p.Error, p.LatencyMS,
		p.PromptTokens, p.CompletionTokens, p.TotalTokens, p.RequestTS, p.ResponseTS,
		p.InputPreview, p.OutputPreview, util.NowISO())
}
