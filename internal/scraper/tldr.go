package scraper

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"time"

	"news-terminal/internal/model"

	"github.com/PuerkitoBio/goquery"
)

func FetchTLDR(limit int) ([]model.Story, error) {
	resp, err := http.Get("https://tldr.tech/")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	publishedAt := tldrPublishedDates(string(body))

	var stories []model.Story
	doc.Find("h3 a").Each(func(i int, s *goquery.Selection) {
		if i >= limit {
			return
		}

		title := strings.TrimSpace(s.Text())
		url, exists := s.Attr("href")
		if !exists || title == "" {
			return
		}

		if !strings.HasPrefix(url, "http") {
			url = "https://tldr.tech" + url
		}

		stories = append(stories, model.Story{
			Title:       title,
			URL:         url,
			StoryURL:    url,
			Source:      "TLDR",
			Points:      0,
			PublishedAt: publishedAt[url],
		})
	})

	return stories, nil
}

// tldrPublishedDates extracts a URL -> publication time map from the Next.js
// flight data embedded in the TLDR homepage. The payload stores strings with
// escaped quotes, so keys look like: \"url\":\"https://...\",\"tier\":...
// Each story object carries a \"published_at\" field further along.
func tldrPublishedDates(html string) map[string]time.Time {
	const (
		urlKey = `\"url\":\"`
		pubKey = `\"published_at\":\"`
		quote  = `\"`
	)

	dates := make(map[string]time.Time)
	for {
		urlIdx := strings.Index(html, urlKey)
		if urlIdx < 0 {
			break
		}
		rest := html[urlIdx+len(urlKey):]
		urlEnd := strings.Index(rest, quote)
		if urlEnd < 0 {
			break
		}
		rawURL := rest[:urlEnd]
		html = rest[urlEnd:]

		pubIdx := strings.Index(html, pubKey)
		if pubIdx < 0 {
			break
		}
		// If the next story starts before a published_at field, this object has
		// none (for example an ad); keep looking from that next story.
		if nextURL := strings.Index(html, urlKey); nextURL >= 0 && nextURL < pubIdx {
			continue
		}

		pubRest := html[pubIdx+len(pubKey):]
		pubEnd := strings.Index(pubRest, quote)
		if pubEnd < 0 {
			break
		}
		if t, ok := parseTLDRDate(pubRest[:pubEnd]); ok {
			dates[rawURL] = t
		}
		html = pubRest[pubEnd:]
	}
	return dates
}

func parseTLDRDate(value string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
