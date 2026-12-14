package scraper

import (
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
)

func TestTLDRPublishedDates(t *testing.T) {
	// Mirrors the escaped Next.js flight payload: story objects carry a url and
	// a published_at field, while some entries (ads) have a url but no date.
	payload := `<script>self.__next_f.push([1,"a:[{\"url\":\"https://example.com/a\",\"tier\":3,\"title\":\"A\",\"published_at\":\"2026-12-11T18:58:55+00:00\"},{\"url\":\"https://example.com/ad\",\"tier\":0},{\"url\":\"https://example.com/b\",\"tier\":4,\"published_at\":\"2026-12-12\"}]"])</script>`

	dates := tldrPublishedDates(payload)

	a, ok := dates["https://example.com/a"]
	if !ok {
		t.Fatal("missing date for https://example.com/a")
	}
	if want := time.Date(2026, 12, 11, 18, 58, 55, 0, time.UTC); !a.Equal(want) {
		t.Errorf("a = %s, want %s", a, want)
	}

	b, ok := dates["https://example.com/b"]
	if !ok {
		t.Fatal("missing date for https://example.com/b")
	}
	if want := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC); !b.Equal(want) {
		t.Errorf("b = %s, want %s", b, want)
	}

	if _, ok := dates["https://example.com/ad"]; ok {
		t.Error("ad without published_at should not get a date")
	}
}

func TestParseTLDRDate(t *testing.T) {
	tests := []struct {
		value string
		want  time.Time
		ok    bool
	}{
		{"2026-12-11T18:58:55+00:00", time.Date(2026, 12, 11, 18, 58, 55, 0, time.UTC), true},
		{"2026-12-11", time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), true},
		{"not-a-date", time.Time{}, false},
	}
	for _, tt := range tests {
		got, ok := parseTLDRDate(tt.value)
		if ok != tt.ok {
			t.Errorf("parseTLDRDate(%q) ok = %v, want %v", tt.value, ok, tt.ok)
			continue
		}
		if ok && !got.Equal(tt.want) {
			t.Errorf("parseTLDRDate(%q) = %s, want %s", tt.value, got, tt.want)
		}
	}
}

func TestLobstersPublishedAt(t *testing.T) {
	html := `<li class="story"><div class="story_liner"><time title="2026-12-13 02:37:00" datetime="2026-12-13 02:37:00" data-at-unix="1797151020">2026-12-13 02:37:00</time></div></li>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatalf("parse document: %v", err)
	}

	got := lobstersPublishedAt(doc.Find(".story").First())
	if want := time.Unix(1797151020, 0); !got.Equal(want) {
		t.Errorf("published at = %s, want %s", got, want)
	}
}
