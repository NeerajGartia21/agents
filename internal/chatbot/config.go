package chatbot

import (
	"os"
	"strings"
)

// Config holds chatbot settings, read from the environment.
type Config struct {
	DefaultProvider string
	DefaultModel    string
	OpenAIKey       string
	AnthropicKey    string
	GeminiKey       string
	IngestionURL    string
	DashboardURL    string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// dashboardURL resolves the public metrics-dashboard link shown in the UI.
// Empty by default so the link is hidden where no dashboard is deployed
// (e.g. Render); docker compose sets DASHBOARD_URL to the local Grafana.
func dashboardURL() string {
	if v := os.Getenv("DASHBOARD_URL"); v != "" {
		return v
	}
	if base := os.Getenv("DASHBOARD_BASE_URL"); base != "" {
		return strings.TrimRight(base, "/") + "/dashboard"
	}
	return ""
}

func LoadConfig() Config {
	return Config{
		DefaultProvider: env("DEFAULT_PROVIDER", "mock"),
		DefaultModel:    env("DEFAULT_MODEL", "mock-1"),
		OpenAIKey:       env("OPENAI_API_KEY", ""),
		AnthropicKey:    env("ANTHROPIC_API_KEY", ""),
		GeminiKey:       env("GEMINI_API_KEY", ""),
		IngestionURL:    env("INGESTION_URL", "http://localhost:8001"),
		DashboardURL:    dashboardURL(),
	}
}

// KeyFor returns the API key for a provider (empty for mock).
func (c Config) KeyFor(provider string) string {
	switch provider {
	case "openai":
		return c.OpenAIKey
	case "anthropic":
		return c.AnthropicKey
	case "gemini":
		return c.GeminiKey
	default:
		return ""
	}
}
