package scraper

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	userAgent = "NewsTerminalBot/1.0"
	// maxPageBytes bounds how much of a remote page is read into memory.
	maxPageBytes = 2 * 1024 * 1024
)

// fetchURL downloads a URL with the application's user agent and a bounded
// response size.
func fetchURL(url string) ([]byte, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch %s: unexpected status %s", url, resp.Status)
	}

	return io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
}

func FetchRawContent(url string) (string, error) {
	body, err := fetchURL(url)
	if err != nil {
		return "", err
	}
	return string(body), nil
}
