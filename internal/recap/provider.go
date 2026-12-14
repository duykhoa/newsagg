package recap

import (
	"encoding/json"
	"fmt"
	"strings"

	"news-terminal/internal/model"
)

type Provider interface {
	GenerateSummaries(stories []model.Story) ([]string, error)
	GenerateFullContentsTUI(stories []model.Story) ([]string, error)
}

// parseStringArray extracts and decodes a JSON array of strings from an LLM
// response, tolerating prose before or after the array. When expected is
// non-negative, the parsed array must contain exactly that many items.
func parseStringArray(text string, expected int) ([]string, error) {
	text = strings.TrimSpace(text)
	if idx := strings.Index(text, "["); idx != -1 {
		if idxEnd := strings.LastIndex(text, "]"); idxEnd > idx {
			text = text[idx : idxEnd+1]
		}
	}

	var items []string
	if err := json.Unmarshal([]byte(text), &items); err != nil {
		return nil, fmt.Errorf("failed to parse JSON response: %w", err)
	}

	if expected >= 0 && len(items) != expected {
		return nil, fmt.Errorf("expected %d items, got %d", expected, len(items))
	}
	return items, nil
}

func NewProvider(provider, ollamaEndpoint, ollamaModel, geminiAPIKey, geminiModel string) (Provider, error) {
	switch provider {
	case "gemini":
		return &GeminiProvider{
			APIKey: geminiAPIKey,
			Model:  geminiModel,
		}, nil
	case "ollama", "":
		return &OllamaProvider{
			Endpoint: ollamaEndpoint,
			Model:    ollamaModel,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported LLM provider: %s", provider)
	}
}
