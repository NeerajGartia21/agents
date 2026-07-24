// Package sdk is the auto-instrumenting wrapper around LLM providers.
//
// Callers use Client.Chat / Client.Stream and every call is automatically
// timed, measured for token usage, PII-redacted, and shipped to the ingestion
// endpoint as an inference log. There is no separate "logging" step.
package sdk

// Message is a single chat turn sent to a provider.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ProviderResponse is the normalised result every provider returns.
type ProviderResponse struct {
	Text             string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// InferenceLog is the payload shipped to the ingestion service.
type InferenceLog struct {
	EventID          string  `json:"event_id"`
	SessionID        string  `json:"session_id"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	Status           string  `json:"status"`
	Error            string  `json:"error,omitempty"`
	LatencyMS        float64 `json:"latency_ms"`
	RequestTS        string  `json:"request_ts"`
	ResponseTS       string  `json:"response_ts"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	InputPreview     string  `json:"input_preview"`
	OutputPreview    string  `json:"output_preview"`
}
