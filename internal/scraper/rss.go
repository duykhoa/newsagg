package scraper

import (
	"encoding/xml"
	"fmt"
	"strings"
	"time"

	"news-terminal/internal/model"
)

const (
	bleepingComputerFeedURL = "https://www.bleepingcomputer.com/feed/"
	krebsOnSecurityFeedURL  = "https://krebsonsecurity.com/feed/"
)

type rssFeed struct {
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title   string `xml:"title"`
	Link    string `xml:"link"`
	GUID    string `xml:"guid"`
	PubDate string `xml:"pubDate"`
}

// FetchBleepingComputer loads the BleepingComputer RSS feed. Each item's link
// points at the full article, which the worker later fetches and cleans up.
func FetchBleepingComputer(limit int) ([]model.Story, error) {
	return fetchRSSStories(bleepingComputerFeedURL, "BleepingComputer", limit)
}

// FetchKrebsOnSecurity loads the Krebs on Security RSS feed. Each item's link
// points at the full article, which the worker later fetches and cleans up.
func FetchKrebsOnSecurity(limit int) ([]model.Story, error) {
	return fetchRSSStories(krebsOnSecurityFeedURL, "KrebsOnSecurity", limit)
}

func fetchRSSStories(feedURL, sourceName string, limit int) ([]model.Story, error) {
	body, err := fetchURL(feedURL)
	if err != nil {
		return nil, err
	}
	return parseRSSStories(body, sourceName, limit)
}

func parseRSSStories(body []byte, sourceName string, limit int) ([]model.Story, error) {
	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("parse rss feed: %w", err)
	}

	var stories []model.Story
	for _, item := range feed.Channel.Items {
		if limit > 0 && len(stories) >= limit {
			break
		}

		title := strings.TrimSpace(item.Title)
		link := strings.TrimSpace(item.Link)
		if link == "" {
			link = strings.TrimSpace(item.GUID)
		}
		if title == "" || link == "" {
			continue
		}

		stories = append(stories, model.Story{
			Title:       title,
			URL:         link,
			StoryURL:    link,
			Source:      sourceName,
			PublishedAt: parseRSSDate(item.PubDate),
		})
	}

	return stories, nil
}

func parseRSSDate(value string) time.Time {
	value = strings.TrimSpace(value)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822} {
		if t, err := time.Parse(layout, value); err == nil {
			return t
		}
	}
	return time.Time{}
}
