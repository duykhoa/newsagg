package recap

import (
	"errors"
	"testing"
)

func TestParseStringArray(t *testing.T) {
	t.Run("plain array", func(t *testing.T) {
		items, err := parseStringArray(`["one","two"]`, 2)
		if err != nil {
			t.Fatalf("parseStringArray: %v", err)
		}
		if len(items) != 2 || items[0] != "one" || items[1] != "two" {
			t.Fatalf("unexpected items: %#v", items)
		}
	})

	t.Run("array surrounded by prose", func(t *testing.T) {
		items, err := parseStringArray("Here you go:\n```json\n[\"one\",\"two\"]\n```\nDone.", 2)
		if err != nil {
			t.Fatalf("parseStringArray: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
	})

	t.Run("brackets inside strings", func(t *testing.T) {
		items, err := parseStringArray(`["a [bracket] and \"quote\"", "two]"]`, 2)
		if err != nil {
			t.Fatalf("parseStringArray: %v", err)
		}
		if len(items) != 2 || items[0] != `a [bracket] and "quote"` || items[1] != "two]" {
			t.Fatalf("unexpected items: %#v", items)
		}
	})

	t.Run("wrong count", func(t *testing.T) {
		items, err := parseStringArray(`["one"]`, 2)
		if err == nil {
			t.Fatal("expected error for mismatched item count")
		}
		var parseErr *ParseError
		if !errors.As(err, &parseErr) || parseErr.Kind != ParseWrongCount {
			t.Fatalf("error = %v, want ParseWrongCount", err)
		}
		if len(items) != 1 || len(ParsePartial(err)) != 1 {
			t.Fatalf("expected partial item to be returned, got %#v", items)
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		if _, err := parseStringArray(`not json`, -1); err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})

	t.Run("truncated array salvages complete leading items", func(t *testing.T) {
		items, err := parseStringArray("```json\n[\"one\",\"two\",\"partial", 3)
		var parseErr *ParseError
		if !errors.As(err, &parseErr) || parseErr.Kind != ParseTruncated {
			t.Fatalf("error = %v, want ParseError truncated", err)
		}
		if len(items) != 2 || items[0] != "one" || items[1] != "two" {
			t.Fatalf("salvaged items = %#v, want one and two", items)
		}
	})

	t.Run("truncated with no closing bracket but fenced", func(t *testing.T) {
		items, err := parseStringArray("```json\n[\"one\",\"tw", 2)
		var parseErr *ParseError
		if !errors.As(err, &parseErr) || parseErr.Kind != ParseTruncated {
			t.Fatalf("error = %v, want ParseError truncated", err)
		}
		if len(items) != 1 || items[0] != "one" {
			t.Fatalf("salvaged items = %#v, want one", items)
		}
	})
}

func TestParseFullContentMarksMaxTokensAsTruncated(t *testing.T) {
	items, err := ParseFullContent(`["one","tw`, 2, FullContentOptions{}, "MAX_TOKENS")
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Kind != ParseTruncated {
		t.Fatalf("error = %v, want ParseTruncated", err)
	}
	if len(items) != 1 || items[0] != "one" {
		t.Fatalf("items = %#v, want one", items)
	}
}

func TestParseFullContentPlainText(t *testing.T) {
	items, err := ParseFullContent("  # Heading\n\nBody  ", 1, FullContentOptions{PlainText: true}, "")
	if err != nil {
		t.Fatalf("ParseFullContent: %v", err)
	}
	if len(items) != 1 || items[0] != "# Heading\n\nBody" {
		t.Fatalf("items = %#v", items)
	}
}
