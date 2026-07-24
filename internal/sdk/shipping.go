package sdk

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

// ShipLog sends an inference log to the ingestion service.
//
// Two rules:
//  1. Never block the chat response (send in a goroutine).
//  2. Never fail loudly (a logging outage must not break the chat).
func ShipLog(ingestionURL string, log InferenceLog) {
	if ingestionURL == "" {
		return
	}
	go func() {
		raw, err := json.Marshal(log)
		if err != nil {
			return
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Post(ingestionURL+"/logs", "application/json", bytes.NewReader(raw))
		if err != nil {
			// In production this would fall back to a local buffer / retry queue.
			return
		}
		resp.Body.Close()
	}()
}
