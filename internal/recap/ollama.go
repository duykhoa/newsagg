package recap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"news-terminal/internal/model"
)

type OllamaProvider struct {
	Endpoint        string
	Model           string
	MaxOutputTokens int
	Timeout         time.Duration
}

type OllamaRequest struct {
	Model   string          `json:"model"`
	Prompt  string          `json:"prompt"`
	Stream  bool            `json:"stream"`
	Format  json.RawMessage `json:"format,omitempty"`
	Options map[string]any  `json:"options,omitempty"`
}

type OllamaResponse struct {
	Response   string `json:"response"`
	DoneReason string `json:"done_reason"`
	Error      string `json:"error"`
}

func (p *OllamaProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	var sb strings.Builder
	sb.WriteString("Summarize each of the following news articles concisely in one sentence. Return ONLY a valid JSON array of strings, where each string is the summary corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s (%s) URL: %s\n", i+1, s.Title, s.Source, s.URL))
	}

	text, doneReason, err := p.generate(sb.String(), true)
	if err != nil {
		return nil, err
	}
	return ParseFullContent(text, len(stories), FullContentOptions{}, doneReason)
}

func (p *OllamaProvider) GenerateFullContentsTUI(stories []model.Story, opts FullContentOptions) ([]string, error) {
	if len(stories) == 0 {
		return nil, nil
	}

	text, doneReason, err := p.generate(BuildFullContentPrompt(stories, opts), !opts.PlainText)
	if err != nil {
		return nil, err
	}
	return ParseFullContent(text, len(stories), opts, doneReason)
}

func (p *OllamaProvider) generate(prompt string, jsonMode bool) (string, string, error) {
	reqBody := OllamaRequest{
		Model:  p.Model,
		Prompt: prompt,
		Stream: false,
	}
	if jsonMode {
		reqBody.Format = json.RawMessage(`"json"`)
	}
	if p.MaxOutputTokens > 0 {
		reqBody.Options = map[string]any{"num_predict": p.MaxOutputTokens}
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", "", err
	}

	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultLLMTimeout
	}
	client := &http.Client{Timeout: timeout}

	resp, err := client.Post(strings.TrimRight(p.Endpoint, "/")+"/api/generate", "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", "", fmt.Errorf("%w: ollama request: %v", ErrTransient, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("%w: read ollama response: %v", ErrTransient, err)
	}

	var ollamaResp OllamaResponse
	decodeErr := json.Unmarshal(body, &ollamaResp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := strings.TrimSpace(ollamaResp.Error)
		if message == "" {
			message = strings.TrimSpace(string(body))
			if len(message) > 500 {
				message = message[:500] + "..."
			}
		}
		err := fmt.Errorf("ollama HTTP %d: %s", resp.StatusCode, message)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500 {
			return "", "", fmt.Errorf("%w: %v", ErrTransient, err)
		}
		return "", "", err
	}
	if decodeErr != nil {
		return "", "", fmt.Errorf("%w: decode ollama response: %v", ErrTransient, decodeErr)
	}
	if ollamaResp.Error != "" {
		return "", "", fmt.Errorf("ollama error: %s", ollamaResp.Error)
	}

	return ollamaResp.Response, ollamaResp.DoneReason, nil
}
