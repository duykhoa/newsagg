package recap

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"news-terminal/internal/model"
)

func newGeminiTestServer(t *testing.T, handler http.HandlerFunc) *GeminiProvider {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &GeminiProvider{APIKey: "test", Model: "test-model", BaseURL: server.URL, MaxOutputTokens: 4096}
}

func TestGeminiFullContentRequestAndParse(t *testing.T) {
	var got GeminiRequest
	provider := newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"[\"cleaned\"]"}]},"finishReason":"STOP"}]}`))
	})

	contents, err := provider.GenerateFullContentsTUI([]model.Story{{Title: "t", RawContent: "raw"}}, FullContentOptions{MaxOutputChars: 100})
	if err != nil {
		t.Fatalf("GenerateFullContentsTUI: %v", err)
	}
	if len(contents) != 1 || contents[0] != "cleaned" {
		t.Fatalf("contents = %#v", contents)
	}
	if got.GenerationConfig == nil || got.GenerationConfig.ResponseMIMEType != "application/json" {
		t.Errorf("generation config = %#v, want JSON mode", got.GenerationConfig)
	}
	if got.GenerationConfig.ResponseSchema == nil || got.GenerationConfig.ResponseSchema.Type != "ARRAY" {
		t.Errorf("response schema = %#v, want array schema", got.GenerationConfig.ResponseSchema)
	}
	if got.GenerationConfig.MaxOutputTokens != 4096 {
		t.Errorf("max output tokens = %d, want 4096", got.GenerationConfig.MaxOutputTokens)
	}
	// Plain-text fallback must not ask for JSON or a response schema.
	got = GeminiRequest{}
	provider = newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"# Cleaned"}]},"finishReason":"STOP"}]}`))
	})
	contents, err = provider.GenerateFullContentsTUI([]model.Story{{Title: "t"}}, FullContentOptions{PlainText: true})
	if err != nil {
		t.Fatalf("plain GenerateFullContentsTUI: %v", err)
	}
	if len(contents) != 1 || contents[0] != "# Cleaned" {
		t.Fatalf("plain contents = %#v", contents)
	}
	if got.GenerationConfig == nil || got.GenerationConfig.ResponseMIMEType != "" || got.GenerationConfig.ResponseSchema != nil {
		t.Errorf("plain generation config = %#v, want no JSON mode", got.GenerationConfig)
	}
}

func TestGeminiHTTPErrorClassification(t *testing.T) {
	provider := newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"quota exceeded"}}`))
	})
	_, err := provider.GenerateFullContentsTUI([]model.Story{{Title: "t"}}, FullContentOptions{})
	if !errors.Is(err, ErrTransient) {
		t.Fatalf("429 error = %v, want ErrTransient", err)
	}

	provider = newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"bad model"}}`))
	})
	_, err = provider.GenerateFullContentsTUI([]model.Story{{Title: "t"}}, FullContentOptions{})
	if err == nil || errors.Is(err, ErrTransient) {
		t.Fatalf("400 error = %v, want fatal error", err)
	}
}

func TestGeminiResponseClassification(t *testing.T) {
	provider := newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`))
	})
	_, err := provider.GenerateFullContentsTUI([]model.Story{{Title: "t"}}, FullContentOptions{})
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("blocked error = %v, want ErrBlocked", err)
	}

	provider = newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	_, err = provider.GenerateFullContentsTUI([]model.Story{{Title: "t"}}, FullContentOptions{})
	if !errors.Is(err, ErrTransient) {
		t.Fatalf("no-candidate error = %v, want ErrTransient", err)
	}

	provider = newGeminiTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"[\"one\",\"tw"}]},"finishReason":"MAX_TOKENS"}]}`))
	})
	items, err := provider.GenerateFullContentsTUI([]model.Story{{Title: "a"}, {Title: "b"}}, FullContentOptions{})
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Kind != ParseTruncated {
		t.Fatalf("MAX_TOKENS error = %v, want truncated ParseError", err)
	}
	if len(items) != 1 || items[0] != "one" {
		t.Fatalf("salvaged items = %#v, want one", items)
	}
}
