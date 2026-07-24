package sdk

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const providerTimeout = 60 * time.Second

// estTokens is a rough estimate (~4 chars/token) used when a provider does not
// return usage.
func estTokens(text string) int {
	if n := len(text) / 4; n > 0 {
		return n
	}
	return 1
}

// Provider is the tiny common interface every vendor implements. Adding a new
// provider is a new type + one entry in GetProvider.
type Provider interface {
	Name() string
	Generate(ctx context.Context, model string, messages []Message) (ProviderResponse, error)
	// Stream sends text chunks on out. It must not close out (the caller does).
	// It should stop and return when ctx is cancelled.
	Stream(ctx context.Context, model string, messages []Message, out chan<- string) error
	// Models lists the model IDs available for this provider (fetched live).
	Models(ctx context.Context) ([]string, error)
}

func httpPostJSON(ctx context.Context, url string, headers map[string]string, body any, timeout time.Duration) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return (&http.Client{Timeout: timeout}).Do(req)
}

func httpGetJSON(ctx context.Context, url string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return (&http.Client{Timeout: providerTimeout}).Do(req)
}

// streamViaGenerate is the fallback for providers without real token streaming.
func streamViaGenerate(ctx context.Context, p Provider, model string, messages []Message, out chan<- string) error {
	resp, err := p.Generate(ctx, model, messages)
	if err != nil {
		return err
	}
	sendChunk(ctx, out, resp.Text)
	return nil
}

// sendChunk writes one chunk to out, or bails out if ctx is cancelled.
// Returns false when cancelled so callers can stop.
func sendChunk(ctx context.Context, out chan<- string, chunk string) bool {
	select {
	case out <- chunk:
		return true
	case <-ctx.Done():
		return false
	}
}

// ---- Mock: offline provider so the whole system runs with no API key ----

type mockProvider struct{}

func (mockProvider) Name() string { return "mock" }

func (mockProvider) reply(messages []Message) string {
	last := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			last = messages[i].Content
			break
		}
	}
	return fmt.Sprintf("Thanks for your message. You said: %q. "+
		"This is a mock response so you can try the app without an API key.", last)
}

func (m mockProvider) Generate(_ context.Context, model string, messages []Message) (ProviderResponse, error) {
	text := m.reply(messages)
	var all strings.Builder
	for _, msg := range messages {
		all.WriteString(msg.Content)
		all.WriteByte(' ')
	}
	pt, ct := estTokens(all.String()), estTokens(text)
	return ProviderResponse{text, pt, ct, pt + ct}, nil
}

func (m mockProvider) Stream(ctx context.Context, model string, messages []Message, out chan<- string) error {
	// A small per-word delay makes streaming visible (and cancellable) in the UI.
	for _, w := range strings.Split(m.reply(messages), " ") {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		if !sendChunk(ctx, out, w+" ") {
			return ctx.Err()
		}
	}
	return nil
}

func (mockProvider) Models(_ context.Context) ([]string, error) {
	return []string{"mock-1"}, nil
}

// ---- OpenAI ----

type openAIProvider struct{ apiKey string }

func (openAIProvider) Name() string { return "openai" }

const openAIURL = "https://api.openai.com/v1/chat/completions"

func (p openAIProvider) headers() (map[string]string, error) {
	if p.apiKey == "" {
		return nil, fmt.Errorf("OPENAI_API_KEY is not set")
	}
	return map[string]string{"Authorization": "Bearer " + p.apiKey}, nil
}

func (p openAIProvider) Generate(ctx context.Context, model string, messages []Message) (ProviderResponse, error) {
	h, err := p.headers()
	if err != nil {
		return ProviderResponse{}, err
	}
	resp, err := httpPostJSON(ctx, openAIURL, h,
		map[string]any{"model": model, "messages": messages}, providerTimeout)
	if err != nil {
		return ProviderResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ProviderResponse{}, fmt.Errorf("openai error: %s", resp.Status)
	}
	var data struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return ProviderResponse{}, err
	}
	text := ""
	if len(data.Choices) > 0 {
		text = data.Choices[0].Message.Content
	}
	return ProviderResponse{text, data.Usage.PromptTokens, data.Usage.CompletionTokens, data.Usage.TotalTokens}, nil
}

func (p openAIProvider) Stream(ctx context.Context, model string, messages []Message, out chan<- string) error {
	h, err := p.headers()
	if err != nil {
		return err
	}
	resp, err := httpPostJSON(ctx, openAIURL, h,
		map[string]any{"model": model, "messages": messages, "stream": true}, providerTimeout)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("openai error: %s", resp.Status)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if strings.TrimSpace(payload) == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct{ Content string } `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil || len(chunk.Choices) == 0 {
			continue
		}
		if c := chunk.Choices[0].Delta.Content; c != "" {
			if !sendChunk(ctx, out, c) {
				return ctx.Err()
			}
		}
	}
	return scanner.Err()
}

func (p openAIProvider) Models(ctx context.Context) ([]string, error) {
	h, err := p.headers()
	if err != nil {
		return nil, err
	}
	resp, err := httpGetJSON(ctx, "https://api.openai.com/v1/models", h)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("openai error: %s", resp.Status)
	}
	var data struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range data.Data {
		if isOpenAIChatModel(m.ID) {
			out = append(out, m.ID)
		}
	}
	sort.Strings(out)
	return out, nil
}

// isOpenAIChatModel keeps the (large) /v1/models list down to chat-capable ids.
func isOpenAIChatModel(id string) bool {
	for _, prefix := range []string{"gpt-", "chatgpt", "o1", "o3", "o4"} {
		if strings.HasPrefix(id, prefix) {
			return true
		}
	}
	return false
}

// ---- Anthropic ----

type anthropicProvider struct{ apiKey string }

func (anthropicProvider) Name() string { return "anthropic" }

const anthropicURL = "https://api.anthropic.com/v1/messages"

func (p anthropicProvider) Generate(ctx context.Context, model string, messages []Message) (ProviderResponse, error) {
	if p.apiKey == "" {
		return ProviderResponse{}, fmt.Errorf("ANTHROPIC_API_KEY is not set")
	}
	// Anthropic takes the system prompt as a separate field.
	system := ""
	chat := make([]Message, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			system = m.Content
		} else {
			chat = append(chat, m)
		}
	}
	body := map[string]any{"model": model, "messages": chat, "max_tokens": 1024}
	if system != "" {
		body["system"] = system
	}
	resp, err := httpPostJSON(ctx, anthropicURL, map[string]string{
		"x-api-key":         p.apiKey,
		"anthropic-version": "2023-06-01",
	}, body, providerTimeout)
	if err != nil {
		return ProviderResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ProviderResponse{}, fmt.Errorf("anthropic error: %s", resp.Status)
	}
	var data struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return ProviderResponse{}, err
	}
	var text strings.Builder
	for _, b := range data.Content {
		text.WriteString(b.Text)
	}
	pt, ct := data.Usage.InputTokens, data.Usage.OutputTokens
	return ProviderResponse{text.String(), pt, ct, pt + ct}, nil
}

func (p anthropicProvider) Stream(ctx context.Context, model string, messages []Message, out chan<- string) error {
	return streamViaGenerate(ctx, p, model, messages, out)
}

func (p anthropicProvider) Models(ctx context.Context) ([]string, error) {
	if p.apiKey == "" {
		return nil, fmt.Errorf("ANTHROPIC_API_KEY is not set")
	}
	resp, err := httpGetJSON(ctx, "https://api.anthropic.com/v1/models", map[string]string{
		"x-api-key":         p.apiKey,
		"anthropic-version": "2023-06-01",
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("anthropic error: %s", resp.Status)
	}
	var data struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(data.Data))
	for _, m := range data.Data {
		// Only Claude chat models (support the messages API + streaming).
		if strings.HasPrefix(m.ID, "claude-") {
			out = append(out, m.ID)
		}
	}
	return out, nil
}

// ---- Gemini ----

type geminiProvider struct{ apiKey string }

func (geminiProvider) Name() string { return "gemini" }

func (p geminiProvider) Generate(ctx context.Context, model string, messages []Message) (ProviderResponse, error) {
	if p.apiKey == "" {
		return ProviderResponse{}, fmt.Errorf("GEMINI_API_KEY is not set")
	}
	url := fmt.Sprintf(
		"https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s",
		model, p.apiKey)

	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Role  string `json:"role"`
		Parts []part `json:"parts"`
	}
	system := ""
	var contents []content
	for _, m := range messages {
		if m.Role == "system" {
			system = m.Content
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, content{Role: role, Parts: []part{{Text: m.Content}}})
	}
	body := map[string]any{"contents": contents}
	if system != "" {
		body["systemInstruction"] = map[string]any{"parts": []part{{Text: system}}}
	}
	resp, err := httpPostJSON(ctx, url, nil, body, providerTimeout)
	if err != nil {
		return ProviderResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ProviderResponse{}, fmt.Errorf("gemini error: %s", resp.Status)
	}
	var data struct {
		Candidates []struct {
			Content struct {
				Parts []part `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		UsageMetadata struct {
			PromptTokenCount     int `json:"promptTokenCount"`
			CandidatesTokenCount int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return ProviderResponse{}, err
	}
	text := ""
	if len(data.Candidates) > 0 && len(data.Candidates[0].Content.Parts) > 0 {
		text = data.Candidates[0].Content.Parts[0].Text
	}
	pt, ct := data.UsageMetadata.PromptTokenCount, data.UsageMetadata.CandidatesTokenCount
	return ProviderResponse{text, pt, ct, pt + ct}, nil
}

func (p geminiProvider) Stream(ctx context.Context, model string, messages []Message, out chan<- string) error {
	return streamViaGenerate(ctx, p, model, messages, out)
}

func (p geminiProvider) Models(ctx context.Context) ([]string, error) {
	if p.apiKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is not set")
	}
	resp, err := httpGetJSON(ctx,
		"https://generativelanguage.googleapis.com/v1beta/models?key="+p.apiKey, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("gemini error: %s", resp.Status)
	}
	var data struct {
		Models []struct {
			Name                       string   `json:"name"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range data.Models {
		hasText, hasStream := false, false
		for _, method := range m.SupportedGenerationMethods {
			switch method {
			case "generateContent":
				hasText = true
			case "streamGenerateContent":
				hasStream = true
			}
		}
		// Only text models that also support streaming.
		if hasText && hasStream {
			out = append(out, strings.TrimPrefix(m.Name, "models/"))
		}
	}
	return out, nil
}

// ---- Registry ----

// GetProvider returns a provider by name. Extend here to add a vendor.
func GetProvider(name, apiKey string) (Provider, error) {
	switch name {
	case "mock":
		return mockProvider{}, nil
	case "openai":
		return openAIProvider{apiKey}, nil
	case "anthropic":
		return anthropicProvider{apiKey}, nil
	case "gemini":
		return geminiProvider{apiKey}, nil
	default:
		return nil, fmt.Errorf("unknown provider: %s", name)
	}
}

// AvailableProviders lists the registered provider names.
func AvailableProviders() []string {
	return []string{"mock", "openai", "anthropic", "gemini"}
}
