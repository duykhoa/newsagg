package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/model"
	"news-terminal/internal/recap"
)

type scriptedProvider struct {
	mu sync.Mutex

	summaryErr error
	contentErr error

	summaryCalls int
	contentCalls int
	summaryText  string
	contentText  string
}

func (p *scriptedProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.summaryCalls++
	if p.summaryErr != nil {
		return nil, p.summaryErr
	}
	text := p.summaryText
	if text == "" {
		text = "recap "
	}
	out := make([]string, len(stories))
	for i, s := range stories {
		out[i] = text + s.Title
	}
	return out, nil
}

func (p *scriptedProvider) GenerateFullContentsTUI(stories []model.Story, opts recap.FullContentOptions) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.contentCalls++
	if p.contentErr != nil {
		return nil, p.contentErr
	}
	text := p.contentText
	if text == "" {
		text = "cleaned "
	}
	out := make([]string, len(stories))
	for i, s := range stories {
		out[i] = text + s.Title
	}
	return out, nil
}

func (p *scriptedProvider) setErrors(summaryErr, contentErr error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.summaryErr = summaryErr
	p.contentErr = contentErr
}

func (p *scriptedProvider) calls() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.summaryCalls, p.contentCalls
}

func newGenerateTestWorker(t *testing.T, provider *scriptedProvider, fetch func(string) (string, error)) (*Worker, *db.DB) {
	t.Helper()
	database := newWorkerTestDB(t)
	w := &Worker{
		db:           database,
		cfg:          &config.Config{BatchSize: 2, FullContentBatchSize: 2, FullContentMaxChars: 100},
		provider:     provider,
		fetchContent: fetch,
		events:       make(chan Event, 64),
		regenerating: make(map[string]bool),
	}
	return w, database
}

func generationStates(t *testing.T, database *db.DB, sourceID int64) map[string]db.GetStoryGenerationStatesBySourceRow {
	t.Helper()
	states, err := database.GetStoryGenerationStates(sourceID)
	if err != nil {
		t.Fatalf("get generation states: %v", err)
	}
	return states
}

func TestGenerateRecapsRecordsFailureThenSucceeds(t *testing.T) {
	provider := &scriptedProvider{summaryErr: errors.New("api down")}
	w, database := newGenerateTestWorker(t, provider, nil)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}
	stories := []model.Story{{
		Title:    "A story",
		URL:      "https://example.com/a",
		StoryURL: "https://news.ycombinator.com/item?id=1",
	}}
	if err := database.SaveStory(stories[0], sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}
	job := db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}

	w.generateRecaps(ctx, job, stories, generationStates(t, database, sourceID))

	state := generationStates(t, database, sourceID)[stories[0].StoryURL]
	if state.RecapStatus != "failed" || state.RecapAttempts != 1 || state.RecapError.String != "api down" {
		t.Fatalf("state after failure = %+v, want failed with attempt 1 and error", state)
	}

	provider.setErrors(nil, nil)
	w.generateRecaps(ctx, job, stories, generationStates(t, database, sourceID))

	state = generationStates(t, database, sourceID)[stories[0].StoryURL]
	if state.RecapStatus != "ready" {
		t.Fatalf("recap status = %q, want ready", state.RecapStatus)
	}
	if state.Recap.String != "recap A story" {
		t.Errorf("recap = %q, want generated summary", state.Recap.String)
	}
	if state.RecapError.Valid {
		t.Errorf("recap error = %q, want cleared", state.RecapError.String)
	}
}

func TestGenerateRecapsStopsAtAttemptCap(t *testing.T) {
	provider := &scriptedProvider{summaryErr: errors.New("api down")}
	w, database := newGenerateTestWorker(t, provider, nil)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}
	stories := []model.Story{{
		Title:    "A story",
		URL:      "https://example.com/a",
		StoryURL: "https://news.ycombinator.com/item?id=1",
	}}
	if err := database.SaveStory(stories[0], sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}
	job := db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}

	for i := 1; i <= maxGenerationAttempts; i++ {
		w.generateRecaps(ctx, job, stories, generationStates(t, database, sourceID))
		state := generationStates(t, database, sourceID)[stories[0].StoryURL]
		if int(state.RecapAttempts) != i {
			t.Fatalf("attempt %d: recap_attempts = %d, want %d", i, state.RecapAttempts, i)
		}
	}

	summaryCallsBefore, _ := provider.calls()
	w.generateRecaps(ctx, job, stories, generationStates(t, database, sourceID))
	summaryCallsAfter, _ := provider.calls()
	if summaryCallsAfter != summaryCallsBefore {
		t.Errorf("provider called after attempt cap: before %d after %d", summaryCallsBefore, summaryCallsAfter)
	}
}

func TestGenerateFullContentRetriesAndReusesRawContent(t *testing.T) {
	provider := &scriptedProvider{contentErr: errors.New("api down")}
	fetches := 0
	w, database := newGenerateTestWorker(t, provider, func(url string) (string, error) {
		fetches++
		return "raw " + url, nil
	})
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}
	stories := []model.Story{{
		Title:    "A story",
		URL:      "https://example.com/a",
		StoryURL: "https://news.ycombinator.com/item?id=1",
	}}
	if err := database.SaveStory(stories[0], sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}
	job := db.GetJobsRow{SourceID: sourceID, Name: "Hacker News"}

	for i := 1; i <= maxGenerationAttempts; i++ {
		w.generateFullContent(ctx, job, stories, nil)
		state := generationStates(t, database, sourceID)[stories[0].StoryURL]
		if state.ContentStatus != "failed" || int(state.ContentAttempts) != i {
			t.Fatalf("attempt %d: state = %+v, want failed attempt %d", i, state, i)
		}
	}
	if fetches != 1 {
		t.Errorf("raw content fetched %d times, want 1 (retries reuse stored raw content)", fetches)
	}

	_, contentCallsBefore := provider.calls()
	w.generateFullContent(ctx, job, stories, nil)
	_, contentCallsAfter := provider.calls()
	if contentCallsAfter != contentCallsBefore {
		t.Errorf("provider called after attempt cap: before %d after %d", contentCallsBefore, contentCallsAfter)
	}

	provider.setErrors(nil, nil)
	// Manual regeneration should reset the attempts and succeed.
	if err := w.RegenerateStory(ctx, stories[0].StoryURL); err != nil {
		t.Fatalf("regenerate story: %v", err)
	}
	waitForContentStatus(t, database, stories[0].StoryURL, "ready")
	state := generationStates(t, database, sourceID)[stories[0].StoryURL]
	if state.ContentAttempts != 0 {
		t.Errorf("content_attempts = %d, want 0 after manual regeneration", state.ContentAttempts)
	}
	if state.FullContentTui.String != "cleaned A story" {
		t.Errorf("full content = %q, want generated content", state.FullContentTui.String)
	}
	if fetches != 1 {
		t.Errorf("raw content fetched %d times, want 1", fetches)
	}
}

func TestRegenerateStoryOnlyFailedPart(t *testing.T) {
	provider := &scriptedProvider{}
	w, database := newGenerateTestWorker(t, provider, func(url string) (string, error) {
		return "raw " + url, nil
	})
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}
	story := model.Story{
		Title:    "A story",
		URL:      "https://example.com/a",
		StoryURL: "https://news.ycombinator.com/item?id=1",
		Recap:    "existing recap",
	}
	if err := database.SaveStory(story, sourceID); err != nil {
		t.Fatalf("save story: %v", err)
	}
	if err := database.SetStoryRecapReady(story.StoryURL, "existing recap"); err != nil {
		t.Fatalf("set recap ready: %v", err)
	}
	if err := database.SetStoryContentFailed(story.StoryURL, "api down"); err != nil {
		t.Fatalf("set content failed: %v", err)
	}

	if err := w.RegenerateStory(ctx, story.StoryURL); err != nil {
		t.Fatalf("regenerate story: %v", err)
	}
	waitForContentStatus(t, database, story.StoryURL, "ready")
	waitForRegenerationIdle(t, w, story.StoryURL)

	summaryCalls, contentCalls := provider.calls()
	if summaryCalls != 0 {
		t.Errorf("summary calls = %d, want 0 (recap already ready)", summaryCalls)
	}
	if contentCalls != 1 {
		t.Errorf("content calls = %d, want 1", contentCalls)
	}

	detail, err := database.GetStoryByURL(ctx, story.StoryURL)
	if err != nil {
		t.Fatalf("get story: %v", err)
	}
	if detail.Recap.String != "existing recap" {
		t.Errorf("recap = %q, want untouched existing recap", detail.Recap.String)
	}
	if detail.FullContentTui.String != "cleaned A story" {
		t.Errorf("full content = %q, want regenerated content", detail.FullContentTui.String)
	}

	if err := w.RegenerateStory(ctx, story.StoryURL); !errors.Is(err, ErrNothingToRegenerate) {
		t.Errorf("second regenerate error = %v, want ErrNothingToRegenerate", err)
	}
}

func waitForRegenerationIdle(t *testing.T, w *Worker, storyURL string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !w.isRegenerating(storyURL) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("story %s regeneration did not finish", storyURL)
}

func waitForContentStatus(t *testing.T, database *db.DB, storyURL, status string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		story, err := database.GetStoryByURL(context.Background(), storyURL)
		if err == nil && story.ContentStatus == status {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("story %s did not reach content status %q", storyURL, status)
}
