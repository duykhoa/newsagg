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

const defaultLLMTimeout = 2 * time.Minute

type GeminiProvider struct {
	APIKey          string
	Model           string
	BaseURL         string
	MaxOutputTokens int
	Timeout         time.Duration
}

type GeminiRequest struct {
	Contents         []GeminiContent         `json:"contents"`
	GenerationConfig *GeminiGenerationConfig `json:"generationConfig,omitempty"`
}

type GeminiContent struct {
	Parts []GeminiPart `json:"parts"`
}

type GeminiPart struct {
	Text    string `json:"text"`
	Thought bool   `json:"thought,omitempty"`
}

type GeminiGenerationConfig struct {
	ResponseMIMEType string        `json:"responseMimeType,omitempty"`
	ResponseSchema   *GeminiSchema `json:"responseSchema,omitempty"`
	MaxOutputTokens  int           `json:"maxOutputTokens,omitempty"`
}

type GeminiSchema struct {
	Type  string        `json:"type"`
	Items *GeminiSchema `json:"items,omitempty"`
}

type GeminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []GeminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (p *GeminiProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	var sb strings.Builder
	sb.WriteString("Summarize each of the following news articles concisely in one sentence. Return ONLY a valid JSON array of strings, where each string is the summary corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s (%s) URL: %s\n", i+1, s.Title, s.Source, s.URL))
	}

	text, finishReason, err := p.generate(sb.String(), true)
	if err != nil {
		return nil, err
	}
	return ParseFullContent(text, len(stories), FullContentOptions{}, finishReason)
}

func (p *GeminiProvider) GenerateFullContentsTUI(stories []model.Story, opts FullContentOptions) ([]string, error) {
	if len(stories) == 0 {
		return nil, nil
	}

	text, finishReason, err := p.generate(BuildFullContentPrompt(stories, opts), !opts.PlainText)
	if err != nil {
		return nil, err
	}
	return ParseFullContent(text, len(stories), opts, finishReason)
}

func (p *GeminiProvider) generate(prompt string, jsonMode bool) (string, string, error) {
	reqBody := GeminiRequest{
		Contents: []GeminiContent{
			{
				Parts: []GeminiPart{{Text: prompt}},
			},
		},
	}
	if jsonMode || p.MaxOutputTokens > 0 {
		cfg := &GeminiGenerationConfig{MaxOutputTokens: p.MaxOutputTokens}
		if jsonMode {
			cfg.ResponseMIMEType = "application/json"
			cfg.ResponseSchema = &GeminiSchema{
				Type:  "ARRAY",
				Items: &GeminiSchema{Type: "STRING"},
			}
		}
		reqBody.GenerationConfig = cfg
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", "", err
	}

	baseURL := p.BaseURL
	if baseURL == "" {
		baseURL = "https://generativelanguage.googleapis.com"
	}
	apiURL := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s", strings.TrimRight(baseURL, "/"), p.Model, p.APIKey)

	resp, err := p.client().Post(apiURL, "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", "", fmt.Errorf("%w: gemini request: %v", ErrTransient, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("%w: read gemini response: %v", ErrTransient, err)
	}

	var geminiResp GeminiResponse
	decodeErr := json.Unmarshal(body, &geminiResp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message := geminiErrorMessage(geminiResp, body)
		err := fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, message)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500 {
			return "", "", fmt.Errorf("%w: %v", ErrTransient, err)
		}
		return "", "", err
	}
	if decodeErr != nil {
		return "", "", fmt.Errorf("%w: decode gemini response: %v", ErrTransient, decodeErr)
	}
	if geminiResp.Error != nil {
		err := fmt.Errorf("gemini error %d (%s): %s", geminiResp.Error.Code, geminiResp.Error.Status, geminiResp.Error.Message)
		if geminiResp.Error.Code == http.StatusTooManyRequests || geminiResp.Error.Code >= 500 {
			return "", "", fmt.Errorf("%w: %v", ErrTransient, err)
		}
		return "", "", err
	}
	if geminiResp.PromptFeedback.BlockReason != "" {
		return "", "", fmt.Errorf("%w: prompt blocked: %s", ErrBlocked, geminiResp.PromptFeedback.BlockReason)
	}
	if len(geminiResp.Candidates) == 0 {
		return "", "", fmt.Errorf("%w: gemini returned no candidates", ErrTransient)
	}

	candidate := geminiResp.Candidates[0]
	if isBlockedFinishReason(candidate.FinishReason) {
		return "", candidate.FinishReason, fmt.Errorf("%w: finish reason %s", ErrBlocked, candidate.FinishReason)
	}

	var sb strings.Builder
	for _, part := range candidate.Content.Parts {
		if part.Thought {
			continue
		}
		sb.WriteString(part.Text)
	}
	return sb.String(), candidate.FinishReason, nil
}

func (p *GeminiProvider) client() *http.Client {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultLLMTimeout
	}
	return &http.Client{Timeout: timeout}
}

func geminiErrorMessage(resp GeminiResponse, body []byte) string {
	if resp.Error != nil && resp.Error.Message != "" {
		return resp.Error.Message
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 500 {
		text = text[:500] + "..."
	}
	if text == "" {
		return "empty response body"
	}
	return text
}

func isBlockedFinishReason(reason string) bool {
	switch strings.ToUpper(reason) {
	case "SAFETY", "RECITATION", "PROHIBITED_CONTENT", "BLOCKLIST", "SPII":
		return true
	default:
		return false
	}
}
