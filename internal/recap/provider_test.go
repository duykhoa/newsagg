package recap

import "testing"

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

	t.Run("wrong count", func(t *testing.T) {
		if _, err := parseStringArray(`["one"]`, 2); err == nil {
			t.Fatal("expected error for mismatched item count")
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		if _, err := parseStringArray(`not json`, -1); err == nil {
			t.Fatal("expected error for invalid JSON")
		}
	})
}
