package recap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"news-terminal/internal/model"
)

type OllamaProvider struct {
	Endpoint string
	Model    string
}

type OllamaRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type OllamaResponse struct {
	Response string `json:"response"`
}

func (p *OllamaProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	var sb strings.Builder
	sb.WriteString("Summarize each of the following news articles concisely in one sentence. Return ONLY a valid JSON array of strings, where each string is the summary corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s (%s) URL: %s\n", i+1, s.Title, s.Source, s.URL))
	}

	reqBody := OllamaRequest{
		Model:  p.Model,
		Prompt: sb.String(),
		Stream: false,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := http.Post(p.Endpoint+"/api/generate", "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var ollamaResp OllamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return nil, err
	}

	return parseStringArray(ollamaResp.Response, len(stories))
}

func (p *OllamaProvider) GenerateFullContentsTUI(stories []model.Story) ([]string, error) {
	if len(stories) == 0 {
		return nil, nil
	}

	var sb strings.Builder
	sb.WriteString("Clean up each of the following news articles, stripping out ads, navigation menus, and boilerplate. Format each one into a clean, TUI-friendly Markdown layout suitable for terminal viewing. Return ONLY a valid JSON array of strings, where each string is the cleaned content corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s\nURL: %s\nRaw Content:\n%s\n\n", i+1, s.Title, s.URL, s.RawContent))
	}

	reqBody := OllamaRequest{
		Model:  p.Model,
		Prompt: sb.String(),
		Stream: false,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := http.Post(p.Endpoint+"/api/generate", "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var ollamaResp OllamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return nil, err
	}

	return parseStringArray(ollamaResp.Response, len(stories))
}
