package ingestion

import (
	"math"
	"sort"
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

// Stats aggregates the most recent logs for the dashboard.
func (s *Store) Stats() (map[string]any, error) {
	rows, err := s.logs.Conn.Query(
		`SELECT provider, status, latency_ms, total_tokens, created_at
		 FROM inference_logs ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type row struct {
		provider, status, createdAt string
		latency                     float64
		tokens                      int
	}
	var logs []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.provider, &r.status, &r.latency, &r.tokens, &r.createdAt); err != nil {
			return nil, err
		}
		logs = append(logs, r)
	}

	total := len(logs)
	errors := 0
	totalTokens := 0
	var okLatencies []float64
	byProvider := map[string]int{}
	for _, l := range logs {
		totalTokens += l.tokens
		byProvider[l.provider]++
		if l.status == "error" {
			errors++
		} else {
			okLatencies = append(okLatencies, l.latency)
		}
	}
	sort.Float64s(okLatencies)

	avg := 0.0
	for _, v := range okLatencies {
		avg += v
	}
	if len(okLatencies) > 0 {
		avg = round2(avg / float64(len(okLatencies)))
	}
	errorRate := 0.0
	if total > 0 {
		errorRate = round4(float64(errors) / float64(total))
	}

	// recent series in chronological order (oldest -> newest)
	recent := make([]map[string]any, 0, len(logs))
	for i := len(logs) - 1; i >= 0; i-- {
		l := logs[i]
		recent = append(recent, map[string]any{
			"latency_ms":   l.latency,
			"status":       l.status,
			"provider":     l.provider,
			"total_tokens": l.tokens,
			"created_at":   l.createdAt,
		})
	}

	return map[string]any{
		"kpis": map[string]any{
			"total_requests": total,
			"error_rate":     errorRate,
			"avg_latency_ms": avg,
			"p95_latency_ms": percentile(okLatencies, 0.95),
			"total_tokens":   totalTokens,
		},
		"by_provider": byProvider,
		"recent":      recent,
	}, nil
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	k := int(math.Ceil(p*float64(len(sorted)))) - 1
	if k < 0 {
		k = 0
	}
	return round2(sorted[k])
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
