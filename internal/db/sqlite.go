package db

import (
	"context"
	"database/sql"
	"time"

	"news-terminal/internal/model"
)

type DB struct {
	*Queries
	Conn *sql.DB
}

func NewDB(conn *sql.DB) *DB {
	return &DB{
		Queries: New(conn),
		Conn:    conn,
	}
}

func (db *DB) UpsertSource(name, category string, refreshInterval int) (int64, error) {
	ctx := context.Background()
	err := db.Queries.UpsertSource(ctx, UpsertSourceParams{
		Name:            name,
		Category:        category,
		RefreshInterval: sql.NullInt64{Int64: int64(refreshInterval), Valid: true},
	})
	if err != nil {
		return 0, err
	}
	return db.Queries.GetSourceIDByName(ctx, name)
}

func (db *DB) SaveStory(story model.Story, sourceID int64) error {
	ctx := context.Background()
	return db.Queries.SaveStory(ctx, SaveStoryParams{
		SourceID:       sql.NullInt64{Int64: sourceID, Valid: true},
		Title:          story.Title,
		Url:            story.URL,
		StoryUrl:       story.StoryURL,
		Points:         sql.NullInt64{Int64: int64(story.Points), Valid: true},
		PublishedAt:    sql.NullTime{Time: story.PublishedAt, Valid: !story.PublishedAt.IsZero()},
		RawContent:     sql.NullString{String: story.RawContent, Valid: story.RawContent != ""},
		Recap:          sql.NullString{String: story.Recap, Valid: story.Recap != ""},
		FullContentTui: sql.NullString{String: story.FullContentTui, Valid: story.FullContentTui != ""},
	})
}

// MarkStoryGenerating records that full content is currently being generated.
func (db *DB) MarkStoryGenerating(storyURL string) error {
	return db.Queries.MarkStoryGenerating(context.Background(), storyURL)
}

// SetStoryContentReady stores generated full content and marks it ready.
func (db *DB) SetStoryContentReady(storyURL, content string) error {
	return db.Queries.SetStoryContentReady(context.Background(), SetStoryContentReadyParams{
		FullContentTui: sql.NullString{String: content, Valid: content != ""},
		StoryUrl:       storyURL,
	})
}

// SetStoryContentFailed marks full content generation as failed and records why.
func (db *DB) SetStoryContentFailed(storyURL, reason string) error {
	return db.Queries.SetStoryContentFailed(context.Background(), SetStoryContentFailedParams{
		ContentError: sql.NullString{String: reason, Valid: reason != ""},
		StoryUrl:     storyURL,
	})
}

// GetStoryURLsWithFullContent returns the story URLs for a source that already
// have generated TUI content, so repeated refreshes can skip them.
func (db *DB) GetStoryURLsWithFullContent(sourceID int64) (map[string]struct{}, error) {
	ctx := context.Background()
	urls, err := db.Queries.GetStoryURLsWithFullContent(ctx, sql.NullInt64{Int64: sourceID, Valid: true})
	if err != nil {
		return nil, err
	}

	result := make(map[string]struct{}, len(urls))
	for _, u := range urls {
		result[u] = struct{}{}
	}
	return result, nil
}

func (db *DB) UpdateSourceRefreshTime(sourceID int64, t time.Time) error {
	ctx := context.Background()
	return db.Queries.UpdateSourceRefreshTime(ctx, UpdateSourceRefreshTimeParams{
		LastRefreshedAt: sql.NullTime{Time: t, Valid: true},
		ID:              sourceID,
	})
}
