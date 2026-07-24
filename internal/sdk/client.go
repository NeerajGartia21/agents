package sdk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"inference/internal/util"
)

const previewLen = 300

// Client is the auto-instrumenting LLM client.
type Client struct {
	ProviderName string
	Model        string
	IngestionURL string
	provider     Provider
}

// NewClient builds a client for the given provider/model.
func NewClient(providerName, model, apiKey, ingestionURL string) (*Client, error) {
	p, err := GetProvider(providerName, apiKey)
	if err != nil {
		return nil, err
	}
	return &Client{ProviderName: providerName, Model: model, IngestionURL: ingestionURL, provider: p}, nil
}

func lastUser(messages []Message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Content
		}
	}
	return ""
}

func preview(text string) string {
	r := []rune(Redact(text))
	if len(r) > previewLen {
		return string(r[:previewLen])
	}
	return string(r)
}

// classifyErr maps an error to a log status. A cancelled request is not a
// failure, so it gets its own "cancelled" status.
func classifyErr(err error) (status, msg string) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "cancelled", "request cancelled"
	}
	return "error", err.Error()
}

// buildLog assembles the log. PII is redacted here, before the log leaves the process.
func (c *Client) buildLog(sessionID, userText, assistantText, status, errStr string,
	latencyMS float64, requestTS, responseTS time.Time, pt, ct, tt int) InferenceLog {
	return InferenceLog{
		EventID:          util.UUID(),
		SessionID:        sessionID,
		Provider:         c.ProviderName,
		Model:            c.Model,
		Status:           status,
		Error:            errStr,
		LatencyMS:        latencyMS,
		RequestTS:        requestTS.Format(time.RFC3339Nano),
		ResponseTS:       responseTS.Format(time.RFC3339Nano),
		PromptTokens:     pt,
		CompletionTokens: ct,
		TotalTokens:      tt,
		InputPreview:     preview(userText),
		OutputPreview:    preview(assistantText),
	}
}

// Chat is a non-streaming call. Returns the reply text and the shipped log.
func (c *Client) Chat(ctx context.Context, sessionID string, messages []Message) (string, InferenceLog, error) {
	userText := lastUser(messages)
	requestTS := time.Now().UTC()
	start := time.Now()

	status, errStr, text := "success", "", ""
	var pt, ct, tt int
	resp, err := c.provider.Generate(ctx, c.Model, messages)
	if err != nil {
		status, errStr = classifyErr(err)
	} else {
		text = resp.Text
		pt, ct, tt = resp.PromptTokens, resp.CompletionTokens, resp.TotalTokens
	}

	latencyMS := float64(time.Since(start).Microseconds()) / 1000.0
	log := c.buildLog(sessionID, userText, text, status, errStr, latencyMS,
		requestTS, time.Now().UTC(), pt, ct, tt)
	ShipLog(c.IngestionURL, log)

	if status == "error" {
		return "", log, fmt.Errorf("%s", errStr)
	}
	return text, log, nil
}

// Stream sends text chunks on out and returns the shipped log once finished.
// It does not close out; the caller does.
func (c *Client) Stream(ctx context.Context, sessionID string, messages []Message, out chan<- string) InferenceLog {
	userText := lastUser(messages)
	requestTS := time.Now().UTC()
	start := time.Now()

	status, errStr := "success", ""
	var full strings.Builder

	inner := make(chan string)
	errCh := make(chan error, 1)
	go func() {
		errCh <- c.provider.Stream(ctx, c.Model, messages, inner)
		close(inner)
	}()
	for chunk := range inner {
		full.WriteString(chunk)
		select {
		case out <- chunk:
		case <-ctx.Done():
		}
	}
	if err := <-errCh; err != nil {
		status, errStr = classifyErr(err)
	}

	text := full.String()
	latencyMS := float64(time.Since(start).Microseconds()) / 1000.0
	// Streaming APIs rarely return usage, so estimate from text.
	var all strings.Builder
	for _, m := range messages {
		all.WriteString(m.Content)
		all.WriteByte(' ')
	}
	pt, ct := estTokens(all.String()), estTokens(text)
	log := c.buildLog(sessionID, userText, text, status, errStr, latencyMS,
		requestTS, time.Now().UTC(), pt, ct, pt+ct)
	ShipLog(c.IngestionURL, log)
	return log
}
