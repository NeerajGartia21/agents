package ingestion

// LogPayload is the contract between the SDK and the ingestion API. It mirrors
// sdk.InferenceLog but lives here so the two services stay decoupled.
//
// Ingestion stores logs only; it never receives full message bodies — just the
// short, redacted previews used for observability.
type LogPayload struct {
	EventID          string  `json:"event_id"`
	SessionID        string  `json:"session_id"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Status           string  `json:"status"`
	Error            string  `json:"error"`
	LatencyMS        float64 `json:"latency_ms"`
	RequestTS        string  `json:"request_ts"`
	ResponseTS       string  `json:"response_ts"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	InputPreview     string  `json:"input_preview"`
	OutputPreview    string  `json:"output_preview"`
}
