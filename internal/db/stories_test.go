package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"news-terminal/internal/model"
)

func TestSaveStoryPreservesGeneratedContentOnUpsert(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	story := model.Story{
		Title:          "A story",
		URL:            "https://example.com/article",
		StoryURL:       "https://news.ycombinator.com/item?id=1",
		Points:         10,
		RawContent:     "<html>raw</html>",
		Recap:          "short recap",
		FullContentTui: "# cleaned article",
	}
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}

	// A later refresh only updates points and has no generated content; the
	// existing raw/recap/full content must be preserved.
	story.Points = 42
	story.RawContent = ""
	story.Recap = ""
	story.FullContentTui = ""
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("upsert story: %v", err)
	}

	rows, err := database.GetStoriesBySource(ctx, GetStoriesBySourceParams{
		SourceID: sql.NullInt64{Int64: sourceID, Valid: true},
		Limit:    10,
		Offset:   0,
	})
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 story, got %d", len(rows))
	}

	row := rows[0]
	if !row.Points.Valid || row.Points.Int64 != 42 {
		t.Errorf("points = %#v, want 42", row.Points)
	}
	if row.Recap.String != "short recap" {
		t.Errorf("recap = %q, want %q", row.Recap.String, "short recap")
	}
	if row.FullContentTui.String != "# cleaned article" {
		t.Errorf("full content = %q, want %q", row.FullContentTui.String, "# cleaned article")
	}

	detail, err := database.GetStoryDetail(ctx, row.ID)
	if err != nil {
		t.Fatalf("get story detail: %v", err)
	}
	if detail.RawContent.String != "<html>raw</html>" {
		t.Errorf("raw content = %q, want %q", detail.RawContent.String, "<html>raw</html>")
	}

	states, err := database.GetStoryGenerationStates(sourceID)
	if err != nil {
		t.Fatalf("get story generation states: %v", err)
	}
	state, ok := states[story.StoryURL]
	if !ok {
		t.Fatalf("expected %q in generation states", story.StoryURL)
	}
	if state.FullContentTui.String != "# cleaned article" || state.ContentStatus != "pending" {
		t.Errorf("state = %#v, want stored content with status pending", state)
	}
}

func TestSaveStoryPersistsAndBackfillsPublishedAt(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	story := model.Story{
		Title:    "A story",
		URL:      "https://example.com/article",
		StoryURL: "https://news.ycombinator.com/item?id=1",
	}
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("save story without date: %v", err)
	}

	// A later refresh with a publication time must fill in the previously
	// NULL published_at on the existing row.
	story.PublishedAt = time.Date(2026, 12, 11, 18, 58, 55, 0, time.UTC)
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("upsert story with date: %v", err)
	}

	rows, err := database.GetStoriesBySource(ctx, GetStoriesBySourceParams{
		SourceID: sql.NullInt64{Int64: sourceID, Valid: true},
		Limit:    10,
		Offset:   0,
	})
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 story, got %d", len(rows))
	}
	if !rows[0].PublishedAt.Valid {
		t.Fatal("published_at is NULL, want a timestamp")
	}
	if !rows[0].PublishedAt.Time.Equal(story.PublishedAt) {
		t.Errorf("published_at = %s, want %s", rows[0].PublishedAt.Time, story.PublishedAt)
	}

	// An upsert without a date must not erase the stored timestamp.
	story.PublishedAt = time.Time{}
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("upsert story without date: %v", err)
	}
	rows, err = database.GetStoriesBySource(ctx, GetStoriesBySourceParams{
		SourceID: sql.NullInt64{Int64: sourceID, Valid: true},
		Limit:    10,
		Offset:   0,
	})
	if err != nil {
		t.Fatalf("get stories: %v", err)
	}
	if !rows[0].PublishedAt.Valid || !rows[0].PublishedAt.Time.Equal(time.Date(2026, 12, 11, 18, 58, 55, 0, time.UTC)) {
		t.Errorf("published_at was erased by date-less upsert: %#v", rows[0].PublishedAt)
	}
}
