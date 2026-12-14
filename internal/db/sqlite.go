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

// SetStoryContentFailed marks full content generation as failed, records why,
// and counts the attempt.
func (db *DB) SetStoryContentFailed(storyURL, reason string) error {
	return db.Queries.SetStoryContentFailed(context.Background(), SetStoryContentFailedParams{
		ContentError: sql.NullString{String: reason, Valid: reason != ""},
		StoryUrl:     storyURL,
	})
}

// MarkStoryRecapGenerating records that the recap is currently being generated.
func (db *DB) MarkStoryRecapGenerating(storyURL string) error {
	return db.Queries.MarkStoryRecapGenerating(context.Background(), storyURL)
}

// SetStoryRecapReady stores a generated recap and marks it ready.
func (db *DB) SetStoryRecapReady(storyURL, recap string) error {
	return db.Queries.SetStoryRecapReady(context.Background(), SetStoryRecapReadyParams{
		Recap:    sql.NullString{String: recap, Valid: recap != ""},
		StoryUrl: storyURL,
	})
}

// SetStoryRecapFailed marks recap generation as failed, records why, and
// counts the attempt.
func (db *DB) SetStoryRecapFailed(storyURL, reason string) error {
	return db.Queries.SetStoryRecapFailed(context.Background(), SetStoryRecapFailedParams{
		RecapError: sql.NullString{String: reason, Valid: reason != ""},
		StoryUrl:   storyURL,
	})
}

// ResetStoryAttempts clears retry counters so a manual regeneration is allowed
// to run and subsequent automatic retries start fresh.
func (db *DB) ResetStoryAttempts(storyURL string) error {
	return db.Queries.ResetStoryAttempts(context.Background(), storyURL)
}

// GetStoryByURL returns the full story row for manual regeneration.
func (db *DB) GetStoryByURL(ctx context.Context, storyURL string) (Story, error) {
	return db.Queries.GetStoryByURL(ctx, storyURL)
}

// GetStoryGenerationStates returns the generation state of every story for a
// source keyed by story_url.
func (db *DB) GetStoryGenerationStates(sourceID int64) (map[string]GetStoryGenerationStatesBySourceRow, error) {
	rows, err := db.Queries.GetStoryGenerationStatesBySource(context.Background(), sql.NullInt64{Int64: sourceID, Valid: true})
	if err != nil {
		return nil, err
	}
	result := make(map[string]GetStoryGenerationStatesBySourceRow, len(rows))
	for _, row := range rows {
		result[row.StoryUrl] = row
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
