package scraper

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"news-terminal/internal/model"

	"github.com/PuerkitoBio/goquery"
)

func FetchLobsters(limit int) ([]model.Story, error) {
	resp, err := http.Get("https://lobste.rs/")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, err
	}

	var stories []model.Story
	doc.Find(".story").Each(func(i int, s *goquery.Selection) {
		if i >= limit {
			return
		}

		linkSel := s.Find("a.u-url")
		title := strings.TrimSpace(linkSel.Text())
		url, _ := linkSel.Attr("href")

		commentSel := s.Find("a.comments_url")
		storyURL, _ := commentSel.Attr("href")
		if storyURL != "" && !strings.HasPrefix(storyURL, "http") {
			storyURL = "https://lobste.rs" + storyURL
		}

		scoreSel := s.Find(".voters a.upvoter, .score")
		pointsStr := strings.TrimSpace(scoreSel.Text())
		if pointsStr == "" {
			if titleAttr, exists := scoreSel.Attr("title"); exists {
				pointsStr = titleAttr
			}
		}
		var points int
		fmt.Sscanf(pointsStr, "%d", &points)

		if storyURL == "" {
			storyURL = url
		}

		stories = append(stories, model.Story{
			Title:       title,
			URL:         url,
			StoryURL:    storyURL,
			Source:      "Lobste.rs",
			Points:      points,
			PublishedAt: lobstersPublishedAt(s),
		})
	})

	return stories, nil
}

// lobstersPublishedAt reads the story's <time> element, preferring the Unix
// timestamp since it is unambiguous, then falling back to the datetime string.
func lobstersPublishedAt(s *goquery.Selection) time.Time {
	timeSel := s.Find("time").First()
	if timeSel.Length() == 0 {
		return time.Time{}
	}
	if unix, exists := timeSel.Attr("data-at-unix"); exists {
		if secs, err := strconv.ParseInt(strings.TrimSpace(unix), 10, 64); err == nil && secs > 0 {
			return time.Unix(secs, 0)
		}
	}
	if datetime, exists := timeSel.Attr("datetime"); exists {
		for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
			if t, err := time.Parse(layout, strings.TrimSpace(datetime)); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}
