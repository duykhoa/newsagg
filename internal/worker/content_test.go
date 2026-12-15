package worker

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	_ "modernc.org/sqlite"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/model"
	"news-terminal/internal/recap"
)

func newWorkerTestDB(t *testing.T) *db.DB {
	t.Helper()

	conn, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { conn.Close() })

	schema, err := os.ReadFile("../db/schema.sql")
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	if _, err := conn.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}

	return db.NewDB(conn)
}

type fakeContentProvider struct {
	batches [][]string
}

func (p *fakeContentProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	return nil, nil
}

func (p *fakeContentProvider) GenerateFullContentsTUI(stories []model.Story, opts recap.FullContentOptions) ([]string, error) {
	titles := make([]string, len(stories))
	contents := make([]string, len(stories))
	for i, s := range stories {
		titles[i] = s.Title
		contents[i] = "cleaned " + s.Title
	}
	p.batches = append(p.batches, titles)
	return contents, nil
}

func TestGenerateFullContentSkipsExistingStories(t *testing.T) {
	database := newWorkerTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	existing := model.Story{
		Title:          "existing",
		URL:            "https://example.com/existing",
		StoryURL:       "https://news.ycombinator.com/item?id=1",
		Recap:          "already summarized",
		FullContentTui: "already cleaned",
	}
	if err := database.SaveStory(existing, sourceID); err != nil {
		t.Fatalf("save existing story: %v", err)
	}

	stories := []model.Story{
		{
			Title:    "existing",
			URL:      "https://example.com/existing",
			StoryURL: "https://news.ycombinator.com/item?id=1",
		},
		{
			Title:    "new",
			URL:      "https://example.com/new",
			StoryURL: "https://news.ycombinator.com/item?id=2",
		},
		{
			Title:    "broken",
			URL:      "https://example.com/broken",
			StoryURL: "https://news.ycombinator.com/item?id=3",
		},
	}

	fetched := map[string]int{}
	provider := &fakeContentProvider{}
	w := &Worker{
		db:       database,
		cfg:      &config.Config{FullContentBatchSize: 3, FullContentMaxChars: 100},
		provider: provider,
		fetchContent: func(url string) (string, error) {
			fetched[url]++
			if url == "https://example.com/broken" {
				return "", errors.New("network error")
			}
			return "<html>" + url + "</html>", nil
		},
	}

	w.generateFullContent(ctx, db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}, stories, nil)

	if fetched["https://example.com/existing"] != 0 {
		t.Error("existing story should not have its raw content fetched")
	}
	if fetched["https://example.com/new"] != 1 {
		t.Errorf("new story fetch count = %d, want 1", fetched["https://example.com/new"])
	}

	if len(provider.batches) != 1 {
		t.Fatalf("expected 1 batch, got %d", len(provider.batches))
	}
	if len(provider.batches[0]) != 1 || provider.batches[0][0] != "new" {
		t.Errorf("batch = %#v, want only the new story", provider.batches[0])
	}

	if stories[0].FullContentTui != "" {
		t.Error("existing story should not be regenerated")
	}
	if stories[1].FullContentTui != "cleaned new" {
		t.Errorf("new story content = %q", stories[1].FullContentTui)
	}
	if stories[1].RawContent != "<html>https://example.com/new</html>" {
		t.Errorf("new story raw content = %q", stories[1].RawContent)
	}
	if stories[2].FullContentTui != "" {
		t.Error("failed fetch should leave content empty")
	}
}

func TestGenerateFullContentRecordsStatuses(t *testing.T) {
	database := newWorkerTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	stories := []model.Story{
		{
			Title:    "new",
			URL:      "https://example.com/new",
			StoryURL: "https://news.ycombinator.com/item?id=1",
		},
		{
			Title:    "broken",
			URL:      "https://example.com/broken",
			StoryURL: "https://news.ycombinator.com/item?id=2",
		},
		{
			Title:    "no-url",
			StoryURL: "https://news.ycombinator.com/item?id=3",
		},
	}
	for _, story := range stories {
		if err := database.SaveStory(story, sourceID); err != nil {
			t.Fatalf("save story: %v", err)
		}
	}

	provider := &fakeContentProvider{}
	w := &Worker{
		db:       database,
		cfg:      &config.Config{FullContentBatchSize: 3, FullContentMaxChars: 100},
		provider: provider,
		fetchContent: func(url string) (string, error) {
			if url == "https://example.com/broken" {
				return "", errors.New("network error")
			}
			return "<html>" + url + "</html>", nil
		},
	}

	w.generateFullContent(ctx, db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}, stories, nil)

	rows, err := database.GetStoriesBySource(ctx, db.GetStoriesBySourceParams{
		SourceID: sql.NullInt64{Int64: sourceID, Valid: true},
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	byURL := make(map[string]db.GetStoriesBySourceRow, len(rows))
	for _, row := range rows {
		byURL[row.StoryUrl] = row
	}

	if got := byURL[stories[0].StoryURL]; got.ContentStatus != "ready" || got.FullContentTui.String == "" {
		t.Errorf("new story = status %q content %q, want ready with content", got.ContentStatus, got.FullContentTui.String)
	}
	if got := byURL[stories[1].StoryURL]; got.ContentStatus != "failed" || !got.ContentError.Valid {
		t.Errorf("broken story = status %q error %v, want failed with an error", got.ContentStatus, got.ContentError)
	}
	if got := byURL[stories[2].StoryURL]; got.ContentStatus != "failed" {
		t.Errorf("no-url story = status %q, want failed", got.ContentStatus)
	}
}

func TestGenerateFullContentUsesSourceContentFetcher(t *testing.T) {
	database := newWorkerTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("BleepingComputer", "security", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	stories := []model.Story{{
		Title:    "security story",
		URL:      "https://example.com/security",
		StoryURL: "https://example.com/security",
	}}
	if err := database.SaveStory(stories[0], sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}

	provider := &fakeContentProvider{}
	w := &Worker{
		db:       database,
		cfg:      &config.Config{FullContentBatchSize: 3, FullContentMaxChars: 100},
		provider: provider,
		fetchContent: func(url string) (string, error) {
			return "default page", nil
		},
	}

	contentFn := func(url string) (string, error) {
		return "<div class=\"articleBody\">extracted body</div>", nil
	}
	w.generateFullContent(ctx, db.GetJobsRow{SourceID: sourceID, Name: "BleepingComputer"}, stories, contentFn)

	if got := stories[0].RawContent; got != "<div class=\"articleBody\">extracted body</div>" {
		t.Errorf("raw content = %q, want extracted article body", got)
	}
}

type failingOneContentProvider struct {
	fakeContentProvider
}

func (p *failingOneContentProvider) GenerateFullContentsTUI(stories []model.Story, opts recap.FullContentOptions) ([]string, error) {
	for _, s := range stories {
		if s.Title == "bad" {
			return nil, &recap.ParseError{Kind: recap.ParseInvalidJSON, Err: errors.New("invalid response")}
		}
	}
	return p.fakeContentProvider.GenerateFullContentsTUI(stories, opts)
}

func TestGenerateFullContentMarksOnlyFailedStory(t *testing.T) {
	database := newWorkerTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	stories := []model.Story{
		{Title: "good", URL: "https://example.com/good", StoryURL: "https://news.ycombinator.com/item?id=10"},
		{Title: "bad", URL: "https://example.com/bad", StoryURL: "https://news.ycombinator.com/item?id=11"},
	}
	for _, story := range stories {
		if err := database.SaveStory(story, sourceID); err != nil {
			t.Fatalf("save story: %v", err)
		}
	}

	provider := &failingOneContentProvider{}
	w := &Worker{
		db:       database,
		cfg:      &config.Config{FullContentBatchSize: 2, FullContentMaxChars: 100, FullContentMaxOutputChars: 100},
		provider: provider,
		fetchContent: func(url string) (string, error) {
			return "raw " + url, nil
		},
	}

	w.generateFullContent(ctx, db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}, stories, nil)

	rows, err := database.GetStoriesBySource(ctx, db.GetStoriesBySourceParams{
		SourceID: sql.NullInt64{Int64: sourceID, Valid: true},
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	byURL := make(map[string]db.GetStoriesBySourceRow, len(rows))
	for _, row := range rows {
		byURL[row.StoryUrl] = row
	}

	if got := byURL[stories[0].StoryURL]; got.ContentStatus != "ready" || got.FullContentTui.String == "" {
		t.Errorf("good story = status %q content %q, want ready with content", got.ContentStatus, got.FullContentTui.String)
	}
	if got := byURL[stories[1].StoryURL]; got.ContentStatus != "failed" || !got.ContentError.Valid {
		t.Errorf("bad story = status %q error %v, want failed with error", got.ContentStatus, got.ContentError)
	}
}

func TestTruncateContent(t *testing.T) {
	if got := truncateContent("hello", 10); got != "hello" {
		t.Errorf("short content = %q", got)
	}
	if got := truncateContent("hello", 3); got != "hel" {
		t.Errorf("truncated content = %q, want %q", got, "hel")
	}
	if got := truncateContent("héllo", 2); got != "hé" {
		t.Errorf("rune truncation = %q, want %q", got, "hé")
	}
	if got := truncateContent("hello", 0); got != "hello" {
		t.Errorf("no-limit content = %q", got)
	}
}
