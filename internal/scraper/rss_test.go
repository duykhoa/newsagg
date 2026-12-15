package scraper

import (
	"strings"
	"testing"
	"time"
)

func TestParseRSSStories(t *testing.T) {
	feed := `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0">
	<channel>
		<title>BleepingComputer</title>
		<item>
			<title><![CDATA[Microsoft 365 flaw let hackers spoof brands]]></title>
			<link>https://www.bleepingcomputer.com/news/security/one/</link>
			<guid>https://www.bleepingcomputer.com/news/security/one/</guid>
			<pubDate>Mon, 14 Dec 2026 09:04:56 -0500</pubDate>
		</item>
		<item>
			<title>Deloitte discloses data breach</title>
			<link>  https://www.bleepingcomputer.com/news/security/two/  </link>
			<pubDate>Mon, 14 Dec 2026 05:40:07 -0500</pubDate>
		</item>
		<item>
			<title>GUID-only item</title>
			<guid>https://www.bleepingcomputer.com/news/security/three/</guid>
			<pubDate>not a date</pubDate>
		</item>
		<item>
			<title></title>
			<link>https://www.bleepingcomputer.com/news/security/empty-title/</link>
		</item>
	</channel>
</rss>`

	stories, err := parseRSSStories([]byte(feed), "BleepingComputer", 3)
	if err != nil {
		t.Fatalf("parse feed: %v", err)
	}
	if len(stories) != 3 {
		t.Fatalf("stories = %d, want 3", len(stories))
	}

	if stories[0].Title != "Microsoft 365 flaw let hackers spoof brands" {
		t.Errorf("title = %q", stories[0].Title)
	}
	if stories[0].URL != "https://www.bleepingcomputer.com/news/security/one/" {
		t.Errorf("url = %q", stories[0].URL)
	}
	if stories[0].StoryURL != stories[0].URL {
		t.Errorf("story url = %q, want %q", stories[0].StoryURL, stories[0].URL)
	}
	if stories[0].Source != "BleepingComputer" {
		t.Errorf("source = %q", stories[0].Source)
	}
	want := time.Date(2026, 12, 14, 14, 4, 56, 0, time.UTC)
	if !stories[0].PublishedAt.Equal(want) {
		t.Errorf("published at = %s, want %s", stories[0].PublishedAt, want)
	}

	if stories[1].URL != "https://www.bleepingcomputer.com/news/security/two/" {
		t.Errorf("trimmed url = %q", stories[1].URL)
	}
	if stories[2].URL != "https://www.bleepingcomputer.com/news/security/three/" {
		t.Errorf("guid fallback url = %q", stories[2].URL)
	}
	if !stories[2].PublishedAt.IsZero() {
		t.Errorf("invalid date = %s, want zero", stories[2].PublishedAt)
	}
}

func TestParseRSSStoriesLimit(t *testing.T) {
	feed := `<rss><channel>
		<item><title>A</title><link>https://example.com/a</link></item>
		<item><title>B</title><link>https://example.com/b</link></item>
	</channel></rss>`

	stories, err := parseRSSStories([]byte(feed), "Test", 1)
	if err != nil {
		t.Fatalf("parse feed: %v", err)
	}
	if len(stories) != 1 || stories[0].Title != "A" {
		t.Fatalf("stories = %#v, want only A", stories)
	}
}

func TestExtractBleepingComputerArticle(t *testing.T) {
	page := `<!doctype html><html><body>
		<nav>Navigation noise</nav>
		<div class="articleBody">
			<p>Attackers exploited a flaw in Microsoft 365.</p>
			<figure><img src="data:image/gif;base64,AAAA"><figcaption>Observed activity</figcaption></figure>
			<div class="article-callout">Sponsored webinar</div>
			<script>alert('noise')</script>
			<div class="cz-related-article-wrapp">Related Articles</div>
		</div>
		<footer>Footer noise</footer>
	</body></html>`

	content, err := extractBleepingComputerArticle([]byte(page))
	if err != nil {
		t.Fatalf("extract article: %v", err)
	}

	if !strings.Contains(content, "Attackers exploited a flaw") {
		t.Errorf("article body missing: %q", content)
	}
	if !strings.Contains(content, "Observed activity") {
		t.Errorf("figure caption missing: %q", content)
	}
	for _, noise := range []string{"Navigation noise", "Footer noise", "Sponsored webinar", "Related Articles", "alert"} {
		if strings.Contains(content, noise) {
			t.Errorf("article body contains noise %q: %q", noise, content)
		}
	}
	if strings.Contains(content, "base64") {
		t.Errorf("article body still contains image data: %q", content)
	}
}

func TestExtractBleepingComputerArticleFallsBack(t *testing.T) {
	page := "<html><body><p>No article selector here</p></body></html>"
	content, err := extractBleepingComputerArticle([]byte(page))
	if err != nil {
		t.Fatalf("extract article: %v", err)
	}
	if content != page {
		t.Errorf("fallback content = %q, want full page", content)
	}
}

func TestExtractKrebsOnSecurityArticle(t *testing.T) {
	page := `<!doctype html><html><body>
		<nav>Navigation noise</nav>
		<article class="post">
			<h1>Patch Tuesday</h1>
			<div class="entry-content">
				<p>Microsoft patched more than 1,300 flaws.</p>
				<div class="wp-caption"><img src="data:image/gif;base64,AAAA"><p class="wp-caption-text">Observed activity</p></div>
				<div class="sharedaddy">Share this</div>
				<div class="jp-relatedposts">Related posts</div>
				<script>alert('noise')</script>
			</div>
		</article>
		<section id="comments"><article class="comment">Reader comment noise</article></section>
		<footer>Footer noise</footer>
	</body></html>`

	content, err := extractKrebsOnSecurityArticle([]byte(page))
	if err != nil {
		t.Fatalf("extract article: %v", err)
	}

	if !strings.Contains(content, "Microsoft patched more than 1,300 flaws") {
		t.Errorf("article body missing: %q", content)
	}
	if !strings.Contains(content, "Observed activity") {
		t.Errorf("caption missing: %q", content)
	}
	for _, noise := range []string{"Navigation noise", "Footer noise", "Reader comment noise", "Share this", "Related posts", "alert"} {
		if strings.Contains(content, noise) {
			t.Errorf("article body contains noise %q: %q", noise, content)
		}
	}
	if strings.Contains(content, "base64") {
		t.Errorf("article body still contains image data: %q", content)
	}
}

func TestExtractKrebsOnSecurityArticleFallsBack(t *testing.T) {
	page := "<html><body><p>No article selector here</p></body></html>"
	content, err := extractKrebsOnSecurityArticle([]byte(page))
	if err != nil {
		t.Fatalf("extract article: %v", err)
	}
	if content != page {
		t.Errorf("fallback content = %q, want full page", content)
	}
}
