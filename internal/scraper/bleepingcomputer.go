package scraper

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

const bleepingComputerArticleSelector = ".articleBody"

// FetchBleepingComputerContent fetches an article and extracts its body so the
// LLM sees the article itself instead of navigation and page boilerplate. The
// full page is returned as a fallback when the selector is not present.
func FetchBleepingComputerContent(url string) (string, error) {
	body, err := fetchURL(url)
	if err != nil {
		return "", err
	}
	return extractBleepingComputerArticle(body)
}

func extractBleepingComputerArticle(body []byte) (string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("parse article: %w", err)
	}

	article := doc.Find(bleepingComputerArticleSelector).First()
	if article.Length() == 0 {
		return string(body), nil
	}

	// Images, scripts, ad callouts, and related links add noise without adding
	// useful text. Keep captions and links inside the article body.
	article.Find("script, style, noscript, iframe, svg, img, picture, video, audio, .article-callout, .cz-related-article-wrapp").Remove()

	html, err := goquery.OuterHtml(article)
	if err != nil {
		return "", fmt.Errorf("render article: %w", err)
	}
	content := strings.TrimSpace(html)
	if content == "" {
		return string(body), nil
	}
	return content, nil
}
