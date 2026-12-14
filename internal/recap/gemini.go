package recap

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"news-terminal/internal/model"
)

type GeminiProvider struct {
	APIKey string
	Model  string
}

type GeminiRequest struct {
	Contents []GeminiContent `json:"contents"`
}

type GeminiContent struct {
	Parts []GeminiPart `json:"parts"`
}

type GeminiPart struct {
	Text string `json:"text"`
}

type GeminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func (p *GeminiProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	var sb strings.Builder
	sb.WriteString("Summarize each of the following news articles concisely in one sentence. Return ONLY a valid JSON array of strings, where each string is the summary corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s (%s) URL: %s\n", i+1, s.Title, s.Source, s.URL))
	}

	reqBody := GeminiRequest{
		Contents: []GeminiContent{
			{
				Parts: []GeminiPart{
					{Text: sb.String()},
				},
			},
		},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", p.Model, p.APIKey)
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var geminiResp GeminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return nil, err
	}

	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		return parseStringArray(geminiResp.Candidates[0].Content.Parts[0].Text, len(stories))
	}

	return nil, fmt.Errorf("failed to parse Gemini response")
}

func (p *GeminiProvider) GenerateFullContentsTUI(stories []model.Story) ([]string, error) {
	if len(stories) == 0 {
		return nil, nil
	}

	var sb strings.Builder
	sb.WriteString("Clean up each of the following news articles, stripping out ads, navigation menus, and boilerplate. Format each one into a clean, TUI-friendly Markdown layout suitable for terminal viewing. Return ONLY a valid JSON array of strings, where each string is the cleaned content corresponding in order to the articles below.\n\n")
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s\nURL: %s\nRaw Content:\n%s\n\n", i+1, s.Title, s.URL, s.RawContent))
	}

	reqBody := GeminiRequest{
		Contents: []GeminiContent{
			{
				Parts: []GeminiPart{
					{Text: sb.String()},
				},
			},
		},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	apiURL := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", p.Model, p.APIKey)
	resp, err := http.Post(apiURL, "application/json", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var geminiResp GeminiResponse
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return nil, err
	}

	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		return parseStringArray(geminiResp.Candidates[0].Content.Parts[0].Text, len(stories))
	}

	return nil, fmt.Errorf("failed to parse Gemini response for full content")
}
