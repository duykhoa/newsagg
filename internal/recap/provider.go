package recap

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"news-terminal/internal/model"
)

// ErrTransient marks provider failures that are worth retrying, such as rate
// limits, server errors, and network timeouts.
var ErrTransient = errors.New("transient LLM error")

// ErrBlocked marks responses the provider refused to generate, for example
// because of a safety or recitation filter.
var ErrBlocked = errors.New("LLM response blocked")

// FullContentOptions controls one or more full-content cleanup requests.
type FullContentOptions struct {
	// MaxInputChars bounds each article's raw content before it is sent to the
	// LLM. Zero disables input truncation.
	MaxInputChars int
	// MaxOutputChars bounds each cleaned article after it is decoded. Zero
	// disables output truncation.
	MaxOutputChars int
	// PlainText asks the provider to return cleaned Markdown directly instead
	// of a JSON array. It is only valid for a single article.
	PlainText bool
}

// Provider turns news stories into summaries and cleaned article content.
type Provider interface {
	GenerateSummaries(stories []model.Story) ([]string, error)
	GenerateFullContentsTUI(stories []model.Story, opts FullContentOptions) ([]string, error)
}

// ProviderOptions configures the LLM providers.
type ProviderOptions struct {
	Provider        string
	OllamaEndpoint  string
	OllamaModel     string
	GeminiAPIKey    string
	GeminiModel     string
	MaxOutputTokens int
	RequestTimeout  time.Duration
}

// ParseErrorKind classifies malformed model output.
type ParseErrorKind string

const (
	ParseInvalidJSON ParseErrorKind = "invalid-json"
	ParseTruncated   ParseErrorKind = "truncated"
	ParseWrongCount  ParseErrorKind = "wrong-count"
)

// ParseError describes malformed model output. Partial holds any complete
// leading array items that could be recovered; callers can accept those and
// retry only the remaining stories.
type ParseError struct {
	Kind    ParseErrorKind
	Err     error
	Partial []string
}

func (e *ParseError) Error() string {
	if len(e.Partial) > 0 {
		return fmt.Sprintf("%s (%d complete item(s) recovered): %v", e.Kind, len(e.Partial), e.Err)
	}
	return fmt.Sprintf("%s: %v", e.Kind, e.Err)
}

func (e *ParseError) Unwrap() error { return e.Err }

// ParsePartial returns complete items recovered from a malformed response.
func ParsePartial(err error) []string {
	var parseErr *ParseError
	if errors.As(err, &parseErr) {
		return parseErr.Partial
	}
	return nil
}

// parseStringArray extracts and decodes a JSON array of strings from an LLM
// response, tolerating prose before or after the array. When expected is
// non-negative, the parsed array must contain exactly that many items.
func parseStringArray(text string, expected int) ([]string, error) {
	text = strings.TrimSpace(text)
	start := strings.Index(text, "[")
	if start == -1 {
		return nil, &ParseError{
			Kind: ParseInvalidJSON,
			Err:  errors.New("no JSON array found in response"),
		}
	}

	end, complete := findArrayEnd(text, start)
	if !complete {
		partial := salvageStrings(text[start+1:])
		return partial, &ParseError{
			Kind:    ParseTruncated,
			Err:     errors.New("response ended before the JSON array was complete"),
			Partial: partial,
		}
	}

	var items []string
	if err := json.Unmarshal([]byte(text[start:end+1]), &items); err != nil {
		partial := salvageStrings(text[start+1 : end+1])
		return partial, &ParseError{
			Kind:    ParseInvalidJSON,
			Err:     err,
			Partial: partial,
		}
	}

	if expected >= 0 && len(items) != expected {
		return items, &ParseError{
			Kind:    ParseWrongCount,
			Err:     fmt.Errorf("expected %d items, got %d", expected, len(items)),
			Partial: items,
		}
	}
	return items, nil
}

// findArrayEnd locates the closing bracket of the array that starts at start.
// It tracks string and escape state so brackets inside article content do not
// end the array early.
func findArrayEnd(text string, start int) (int, bool) {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		c := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return len(text), false
}

// salvageStrings reads the leading run of complete JSON strings from a partial
// array body. It stops at the first incomplete or malformed value.
func salvageStrings(body string) []string {
	var items []string
	i := 0
	for i < len(body) {
		for i < len(body) && (body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n' || body[i] == ',') {
			i++
		}
		if i >= len(body) || body[i] != '"' {
			break
		}
		start := i
		i++
		escaped := false
		closed := false
		for i < len(body) {
			c := body[i]
			if escaped {
				escaped = false
				i++
				continue
			}
			if c == '\\' {
				escaped = true
				i++
				continue
			}
			if c == '"' {
				closed = true
				i++
				break
			}
			i++
		}
		if !closed {
			break
		}
		var item string
		if err := json.Unmarshal([]byte(body[start:i]), &item); err != nil {
			break
		}
		items = append(items, item)
	}
	return items
}

// ParseFullContent decodes a full-content response. In plain-text mode the
// response is returned as a single item.
func ParseFullContent(text string, expected int, opts FullContentOptions, finishReason string) ([]string, error) {
	if opts.PlainText {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, &ParseError{Kind: ParseInvalidJSON, Err: errors.New("empty plain-text response")}
		}
		return []string{text}, nil
	}

	items, err := parseStringArray(text, expected)
	if err == nil {
		return items, nil
	}

	if strings.EqualFold(finishReason, "MAX_TOKENS") || strings.EqualFold(finishReason, "length") {
		var parseErr *ParseError
		if errors.As(err, &parseErr) {
			parseErr.Kind = ParseTruncated
			parseErr.Err = fmt.Errorf("model hit its output limit: %w", parseErr.Err)
			return items, parseErr
		}
		return items, &ParseError{Kind: ParseTruncated, Err: err, Partial: items}
	}
	return items, err
}

// BuildFullContentPrompt constructs the cleanup prompt shared by providers.
func BuildFullContentPrompt(stories []model.Story, opts FullContentOptions) string {
	var sb strings.Builder
	if opts.PlainText {
		sb.WriteString("Clean up the following news article, stripping out ads, navigation menus, and boilerplate. Format it into a clean, TUI-friendly Markdown layout suitable for terminal viewing. Return ONLY the cleaned Markdown, with no JSON, commentary, or surrounding code fences.\n\n")
	} else {
		sb.WriteString("Clean up each of the following news articles, stripping out ads, navigation menus, and boilerplate. Format each one into a clean, TUI-friendly Markdown layout suitable for terminal viewing. Return ONLY a valid JSON array of strings, where each string is the cleaned content corresponding in order to the articles below.\n\n")
	}
	if opts.MaxOutputChars > 0 {
		sb.WriteString(fmt.Sprintf("Keep each cleaned article under %d characters. Do not omit the article or leave it empty.\n\n", opts.MaxOutputChars))
	}
	for i, s := range stories {
		sb.WriteString(fmt.Sprintf("[%d] Title: %s\nURL: %s\nRaw Content:\n%s\n\n", i+1, s.Title, s.URL, s.RawContent))
	}
	return sb.String()
}

func NewProvider(provider, ollamaEndpoint, ollamaModel, geminiAPIKey, geminiModel string) (Provider, error) {
	return NewProviderWithOptions(ProviderOptions{
		Provider:       provider,
		OllamaEndpoint: ollamaEndpoint,
		OllamaModel:    ollamaModel,
		GeminiAPIKey:   geminiAPIKey,
		GeminiModel:    geminiModel,
	})
}

func NewProviderWithOptions(opts ProviderOptions) (Provider, error) {
	switch opts.Provider {
	case "gemini":
		return &GeminiProvider{
			APIKey:          opts.GeminiAPIKey,
			Model:           opts.GeminiModel,
			MaxOutputTokens: opts.MaxOutputTokens,
			Timeout:         opts.RequestTimeout,
		}, nil
	case "ollama", "":
		return &OllamaProvider{
			Endpoint:        opts.OllamaEndpoint,
			Model:           opts.OllamaModel,
			MaxOutputTokens: opts.MaxOutputTokens,
			Timeout:         opts.RequestTimeout,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported LLM provider: %s", opts.Provider)
	}
}
