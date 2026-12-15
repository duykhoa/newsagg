package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/model"
	"news-terminal/internal/recap"
	"news-terminal/internal/scraper"
)

const (
	// schedulerTick controls how often the DB is checked for due jobs.
	schedulerTick = 30 * time.Second
	backoffBase   = 5 * time.Second
	backoffMax    = 5 * time.Minute
	// maxGenerationAttempts caps automatic retries of failed recap or full
	// content generation. Manual regeneration bypasses the cap.
	maxGenerationAttempts = 3
)

// ErrNothingToRegenerate is returned when a story already has all of its
// generated content.
var ErrNothingToRegenerate = errors.New("nothing to regenerate")

// SourceDef describes a news source and how to fetch it.
type SourceDef struct {
	Name            string
	Category        string
	FetchFn         func(limit int) ([]model.Story, error)
	ContentFn       func(url string) (string, error)
	RefreshInterval time.Duration
}

// DefaultSources are the news sources the app refreshes from.
var DefaultSources = []SourceDef{
	{Name: "Hacker News", Category: "tech news", FetchFn: scraper.FetchHackerNews, RefreshInterval: 4 * time.Hour},
	{Name: "Lobsters", Category: "tech news", FetchFn: scraper.FetchLobsters, RefreshInterval: 4 * time.Hour},
	{Name: "TLDR", Category: "tech news", FetchFn: scraper.FetchTLDR, RefreshInterval: 4 * time.Hour},
	{
		Name:            "BleepingComputer",
		Category:        "security",
		FetchFn:         scraper.FetchBleepingComputer,
		ContentFn:       scraper.FetchBleepingComputerContent,
		RefreshInterval: 4 * time.Hour,
	},
	{
		Name:            "KrebsOnSecurity",
		Category:        "security",
		FetchFn:         scraper.FetchKrebsOnSecurity,
		ContentFn:       scraper.FetchKrebsOnSecurityContent,
		RefreshInterval: 4 * time.Hour,
	},
}

// Job is an immutable snapshot of a persisted refresh job.
type Job struct {
	SourceID        int64
	SourceName      string
	State           string
	LastRun         time.Time
	LastSuccess     time.Time
	NextRun         time.Time
	LastError       string
	RetryCount      int
	RefreshInterval time.Duration
}

// IsRunning reports whether the job is currently being executed.
func (j Job) IsRunning() bool { return j.State == "running" }

// Event states reported through Worker.Events.
const (
	EventSuccess      = "success"
	EventFailed       = "failed"
	EventSaved        = "saved"
	EventStoryUpdated = "story-updated"
)

// Event describes the outcome of a completed refresh so the UI can notify the
// user without the worker writing to the terminal.
type Event struct {
	SourceName string
	State      string
	StoryCount int
	StoryURL   string
	Err        string
	NextRun    time.Time
}

// Worker runs scheduled refreshes for all sources and persists their state.
type Worker struct {
	db           *db.DB
	cfg          *config.Config
	provider     recap.Provider
	fetchContent func(url string) (string, error)

	stopCh   chan struct{}
	wakeCh   chan struct{}
	stopOnce sync.Once

	mu      sync.Mutex
	running map[int64]bool
	// regenerating guards against duplicate manual regeneration of the same
	// story while a refresh is generating it or the user presses g twice.
	regenerating map[string]bool

	// events is a best-effort feed of completed refreshes. Sends never block;
	// if the consumer is gone the event is simply dropped.
	events chan Event

	wg sync.WaitGroup
}

// NewWorker creates a worker. It does not start any goroutines.
func NewWorker(database *db.DB, cfg *config.Config) (*Worker, error) {
	provider, err := recap.NewProviderWithOptions(recap.ProviderOptions{
		Provider:        cfg.Provider,
		OllamaEndpoint:  cfg.OllamaEndpoint,
		OllamaModel:     cfg.OllamaModel,
		GeminiAPIKey:    cfg.GeminiAPIKey,
		GeminiModel:     cfg.GeminiModel,
		MaxOutputTokens: cfg.LLMMaxOutputTokens,
		RequestTimeout:  cfg.LLMRequestTimeout(),
	})
	if err != nil {
		return nil, err
	}

	return &Worker{
		db:           database,
		cfg:          cfg,
		provider:     provider,
		fetchContent: scraper.FetchRawContent,
		stopCh:       make(chan struct{}),
		wakeCh:       make(chan struct{}, 1),
		running:      make(map[int64]bool),
		regenerating: make(map[string]bool),
		events:       make(chan Event, 32),
	}, nil
}

// Start seeds source/job rows and launches the scheduler.
func (w *Worker) Start(ctx context.Context) error {
	now := time.Now()

	// Existing sources may already have been refreshed before the jobs table
	// existed. Use last_refreshed_at to avoid an unnecessary fetch on upgrade.
	existing := make(map[string]db.Source)
	if sources, err := w.db.GetSources(ctx); err == nil {
		for _, src := range sources {
			existing[src.Name] = src
		}
	}

	for _, src := range DefaultSources {
		sourceID, err := w.db.UpsertSource(src.Name, src.Category, int(src.RefreshInterval.Seconds()))
		if err != nil {
			log.Printf("worker: failed to upsert source %s: %v", src.Name, err)
			continue
		}

		nextRun := now
		if prev, ok := existing[src.Name]; ok && prev.LastRefreshedAt.Valid {
			if candidate := prev.LastRefreshedAt.Time.Add(src.RefreshInterval); candidate.After(now) {
				nextRun = candidate
			}
		}

		if err := w.db.SeedJob(ctx, db.SeedJobParams{
			SourceID:        sourceID,
			RefreshInterval: int64(src.RefreshInterval.Seconds()),
			NextRunAt:       nextRun,
			UpdatedAt:       now,
		}); err != nil {
			log.Printf("worker: failed to seed job for %s: %v", src.Name, err)
		}
	}

	// A job left in "running" at boot means the previous process died mid-run.
	if err := w.db.ResetInterruptedJobs(ctx, db.ResetInterruptedJobsParams{
		NextRunAt: now,
		UpdatedAt: now,
	}); err != nil {
		log.Printf("worker: failed to reset interrupted jobs: %v", err)
	}

	w.wg.Add(1)
	go w.run(ctx)
	return nil
}

// Stop signals the scheduler to stop and waits for in-flight jobs. It gives
// them a bounded window so a hung network call cannot block shutdown; any job
// still running is recovered via ResetInterruptedJobs on the next start.
func (w *Worker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })

	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(15 * time.Second):
		log.Println("worker: timed out waiting for in-flight jobs; they will be requeued on next start")
	}
}

func (w *Worker) run(ctx context.Context) {
	defer w.wg.Done()

	ticker := time.NewTicker(schedulerTick)
	defer ticker.Stop()

	w.dispatch(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopCh:
			return
		case <-w.wakeCh:
			w.dispatch(ctx)
		case <-ticker.C:
			w.dispatch(ctx)
		}
	}
}

func (w *Worker) dispatch(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	jobs, err := w.db.GetJobs(context.Background())
	if err != nil {
		log.Printf("worker: failed to load jobs: %v", err)
		return
	}

	now := time.Now()
	for _, job := range jobs {
		if job.State == "running" || job.NextRunAt.After(now) {
			continue
		}
		if !w.markRunning(job.SourceID) {
			continue
		}

		j := job
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			defer w.unmarkRunning(j.SourceID)
			w.executeJob(ctx, j)
		}()
	}
}

func (w *Worker) executeJob(ctx context.Context, job db.GetJobsRow) {
	now := time.Now()
	claimed, err := w.db.ClaimJob(context.Background(), db.ClaimJobParams{
		LastRunAt: sql.NullTime{Time: now, Valid: true},
		UpdatedAt: now,
		SourceID:  job.SourceID,
	})
	if err != nil {
		log.Printf("worker: failed to claim job %s: %v", job.Name, err)
		return
	}
	if claimed == 0 {
		return
	}

	fetchFn := fetchFnFor(job.Name)
	if fetchFn == nil {
		w.failJob(job, fmt.Errorf("no fetcher for source %q", job.Name))
		return
	}

	stories, err := fetchFn(w.cfg.BatchSize)
	if err != nil {
		w.failJob(job, fmt.Errorf("fetch failed: %w", err))
		return
	}

	// Persist stories before enrichment so they are visible in the UI right
	// away, with a pending content status while generation is still running.
	saved := 0
	for _, story := range stories {
		select {
		case <-ctx.Done():
			w.failJob(job, errors.New("job cancelled"))
			return
		default:
		}

		if err := w.db.SaveStory(story, job.SourceID); err != nil {
			w.failJob(job, fmt.Errorf("save story failed: %w", err))
			return
		}
		saved++
	}
	w.emit(Event{
		SourceName: job.Name,
		State:      EventSaved,
		StoryCount: saved,
	})

	if w.provider != nil && len(stories) > 0 {
		states, err := w.db.GetStoryGenerationStates(job.SourceID)
		if err != nil {
			log.Printf("worker: failed to load generation states for %s: %v", job.Name, err)
			states = map[string]db.GetStoryGenerationStatesBySourceRow{}
		}

		w.generateRecaps(ctx, job, stories, states)
		w.generateFullContent(ctx, job, stories, contentFnFor(job.Name))
	}

	now = time.Now()
	if err := w.db.UpdateSourceRefreshTime(job.SourceID, now); err != nil {
		w.failJob(job, fmt.Errorf("update refresh time failed: %w", err))
		return
	}

	interval := time.Duration(job.RefreshInterval) * time.Second
	if interval <= 0 {
		interval = 4 * time.Hour
	}
	next := now.Add(interval)

	if err := w.db.MarkJobSuccess(context.Background(), db.MarkJobSuccessParams{
		LastSuccessAt: sql.NullTime{Time: now, Valid: true},
		NextRunAt:     next,
		UpdatedAt:     now,
		SourceID:      job.SourceID,
	}); err != nil {
		log.Printf("worker: failed to mark job success for %s: %v", job.Name, err)
		return
	}

	log.Printf("worker: refreshed %s (%d stories), next run %s", job.Name, len(stories), next.Format(time.RFC3339))
	w.emit(Event{
		SourceName: job.Name,
		State:      EventSuccess,
		StoryCount: len(stories),
		NextRun:    next,
	})
}

// generateRecaps generates summaries for stories whose recap is missing or
// failed, up to maxGenerationAttempts automatic tries per story.
func (w *Worker) generateRecaps(ctx context.Context, job db.GetJobsRow, stories []model.Story, states map[string]db.GetStoryGenerationStatesBySourceRow) {
	byURL := make(map[string]int, len(stories))
	for i := range stories {
		byURL[stories[i].StoryURL] = i
	}

	var pending []model.Story
	for i := range stories {
		url := stories[i].StoryURL
		if url == "" {
			continue
		}
		state := states[url]
		if state.RecapStatus == "ready" {
			continue
		}
		if state.RecapStatus != "failed" && state.Recap.Valid && strings.TrimSpace(state.Recap.String) != "" {
			continue
		}
		if state.RecapStatus == "failed" && state.RecapAttempts >= maxGenerationAttempts {
			continue
		}
		if w.isRegenerating(url) {
			continue
		}

		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := w.db.MarkStoryRecapGenerating(url); err != nil {
			log.Printf("worker: failed to mark recap generating for %q: %v", url, err)
		}
		w.emitStoryUpdated(job, url)
		pending = append(pending, stories[i])
	}
	if len(pending) == 0 {
		return
	}

	batchSize := w.cfg.BatchSize
	if batchSize <= 0 {
		batchSize = 25
	}
	for i := 0; i < len(pending); i += batchSize {
		end := i + batchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[i:end]

		summaries, err := w.provider.GenerateSummaries(batch)
		if err != nil {
			log.Printf("worker: failed to generate summaries for %s: %v", job.Name, err)
			for _, story := range batch {
				w.failStoryRecap(job, story.StoryURL, err.Error())
			}
			continue
		}
		for j, story := range batch {
			if j >= len(summaries) || strings.TrimSpace(summaries[j]) == "" {
				w.failStoryRecap(job, story.StoryURL, "provider returned no summary")
				continue
			}
			if err := w.db.SetStoryRecapReady(story.StoryURL, summaries[j]); err != nil {
				log.Printf("worker: failed to save recap for %q: %v", story.StoryURL, err)
				w.failStoryRecap(job, story.StoryURL, err.Error())
				continue
			}
			if idx, ok := byURL[story.StoryURL]; ok {
				stories[idx].Recap = summaries[j]
			}
			w.emitStoryUpdated(job, story.StoryURL)
		}
	}
}

// failStoryRecap records a recap-generation failure for a story.
func (w *Worker) failStoryRecap(job db.GetJobsRow, storyURL, reason string) {
	if storyURL == "" {
		return
	}
	if err := w.db.SetStoryRecapFailed(storyURL, reason); err != nil {
		log.Printf("worker: failed to record recap failure for %q: %v", storyURL, err)
	}
	w.emitStoryUpdated(job, storyURL)
}

// generateFullContent fetches raw article content for stories that do not have
// TUI content yet and cleans it up in batches. Failed stories are retried on
// later refreshes up to maxGenerationAttempts. A nil contentFn falls back to
// the worker's default raw content fetcher.
func (w *Worker) generateFullContent(ctx context.Context, job db.GetJobsRow, stories []model.Story, contentFn func(url string) (string, error)) {
	if contentFn == nil {
		contentFn = w.fetchContent
	}

	states, err := w.db.GetStoryGenerationStates(job.SourceID)
	if err != nil {
		log.Printf("worker: failed to load generation states for %s: %v", job.Name, err)
		states = map[string]db.GetStoryGenerationStatesBySourceRow{}
	}

	var pending []model.Story
	for i := range stories {
		url := stories[i].StoryURL
		if url == "" {
			continue
		}
		state := states[url]
		if state.ContentStatus == "ready" {
			continue
		}
		if state.ContentStatus != "failed" && state.FullContentTui.Valid && strings.TrimSpace(state.FullContentTui.String) != "" {
			continue
		}
		if state.ContentStatus == "failed" && state.ContentAttempts >= maxGenerationAttempts {
			continue
		}
		if w.isRegenerating(url) {
			continue
		}

		select {
		case <-ctx.Done():
			return
		default:
		}

		if stories[i].RawContent == "" && state.RawContent.Valid {
			stories[i].RawContent = truncateContent(state.RawContent.String, w.cfg.FullContentMaxChars)
		} else if stories[i].RawContent != "" {
			stories[i].RawContent = truncateContent(stories[i].RawContent, w.cfg.FullContentMaxChars)
		}

		if stories[i].URL == "" {
			w.failStoryContent(job, stories[i].StoryURL, "no article URL available")
			continue
		}

		if err := w.db.MarkStoryGenerating(url); err != nil {
			log.Printf("worker: failed to mark %q generating: %v", url, err)
		}
		w.emitStoryUpdated(job, url)

		if stories[i].RawContent == "" {
			raw, ferr := contentFn(stories[i].URL)
			if ferr != nil {
				log.Printf("worker: failed to fetch raw content for %q: %v", stories[i].URL, ferr)
				w.failStoryContent(job, url, fmt.Sprintf("fetch content: %v", ferr))
				continue
			}
			stories[i].RawContent = truncateContent(raw, w.cfg.FullContentMaxChars)
		}

		if err := w.db.SaveStory(stories[i], job.SourceID); err != nil {
			log.Printf("worker: failed to save raw content for %q: %v", stories[i].StoryURL, err)
		}
		pending = append(pending, stories[i])
	}

	if len(pending) == 0 {
		return
	}

	failures := recap.GenerateFullContents(w.provider, pending, w.cfg.FullContentBatchSize, recap.FullContentOptions{
		MaxInputChars:  w.cfg.FullContentMaxChars,
		MaxOutputChars: w.cfg.FullContentMaxOutputChars,
	})
	failureByIndex := make(map[int]error, len(failures))
	for _, failure := range failures {
		failureByIndex[failure.Index] = failure.Err
		log.Printf("worker: failed to generate full content for %q: %v", failure.StoryURL, failure.Err)
	}

	// pending holds copies, so copy generated content back onto the stories
	// that were persisted above.
	byStoryURL := make(map[string]int, len(stories))
	for i := range stories {
		byStoryURL[stories[i].StoryURL] = i
	}

	generated := 0
	for i, story := range pending {
		if story.FullContentTui == "" {
			reason := "full content generation failed"
			if err, ok := failureByIndex[i]; ok && err != nil {
				reason = err.Error()
			}
			w.failStoryContent(job, story.StoryURL, reason)
			continue
		}
		if err := w.db.SetStoryContentReady(story.StoryURL, story.FullContentTui); err != nil {
			log.Printf("worker: failed to save full content for %q: %v", story.StoryURL, err)
			w.failStoryContent(job, story.StoryURL, err.Error())
			continue
		}
		if idx, ok := byStoryURL[story.StoryURL]; ok {
			stories[idx].FullContentTui = story.FullContentTui
		}
		w.emitStoryUpdated(job, story.StoryURL)
		generated++
	}

	log.Printf("worker: generated full content for %d/%d stories from %s", generated, len(stories), job.Name)
}

// RegenerateStory retries only the recap and/or full content that is missing or
// failed for a story. Attempt counters are reset so automatic retries get a
// fresh budget. The generation itself runs in the background; progress is
// reported through EventStoryUpdated.
func (w *Worker) RegenerateStory(ctx context.Context, storyURL string) error {
	if w.provider == nil {
		return errors.New("no LLM provider configured")
	}
	if storyURL == "" {
		return ErrNothingToRegenerate
	}
	if !w.beginRegeneration(storyURL) {
		return errors.New("regeneration already in progress")
	}

	story, err := w.db.GetStoryByURL(ctx, storyURL)
	if err != nil {
		w.endRegeneration(storyURL)
		return err
	}

	needRecap := story.RecapStatus == "failed" || !story.Recap.Valid || strings.TrimSpace(story.Recap.String) == ""
	needContent := story.ContentStatus == "failed" || !story.FullContentTui.Valid || strings.TrimSpace(story.FullContentTui.String) == ""
	if !needRecap && !needContent {
		w.endRegeneration(storyURL)
		return ErrNothingToRegenerate
	}

	if err := w.db.ResetStoryAttempts(storyURL); err != nil {
		w.endRegeneration(storyURL)
		return err
	}

	sourceName := w.sourceName(story.SourceID)
	job := db.GetJobsRow{SourceID: sourceIDValue(story.SourceID), Name: sourceName}

	if needRecap {
		if err := w.db.MarkStoryRecapGenerating(storyURL); err != nil {
			log.Printf("worker: failed to mark recap generating for %q: %v", storyURL, err)
		}
		w.emitStoryUpdated(job, storyURL)
	}
	if needContent {
		if err := w.db.MarkStoryGenerating(storyURL); err != nil {
			log.Printf("worker: failed to mark %q generating: %v", storyURL, err)
		}
		w.emitStoryUpdated(job, storyURL)
	}

	go func() {
		defer w.endRegeneration(storyURL)
		w.regenerateStory(ctx, job, story, needRecap, needContent, sourceName)
	}()
	return nil
}

func (w *Worker) regenerateStory(ctx context.Context, job db.GetJobsRow, story db.Story, needRecap, needContent bool, sourceName string) {
	item := model.Story{
		Title:          story.Title,
		URL:            story.Url,
		StoryURL:       story.StoryUrl,
		Source:         sourceName,
		Recap:          story.Recap.String,
		RawContent:     story.RawContent.String,
		FullContentTui: story.FullContentTui.String,
	}

	if needRecap {
		select {
		case <-ctx.Done():
			return
		default:
		}

		summaries, err := w.provider.GenerateSummaries([]model.Story{item})
		switch {
		case err != nil:
			w.failStoryRecap(job, item.StoryURL, err.Error())
		case len(summaries) == 0 || strings.TrimSpace(summaries[0]) == "":
			w.failStoryRecap(job, item.StoryURL, "provider returned no summary")
		default:
			if serr := w.db.SetStoryRecapReady(item.StoryURL, summaries[0]); serr != nil {
				w.failStoryRecap(job, item.StoryURL, serr.Error())
			} else {
				item.Recap = summaries[0]
				w.emitStoryUpdated(job, item.StoryURL)
			}
		}
	}

	if !needContent {
		return
	}

	select {
	case <-ctx.Done():
		return
	default:
	}

	if item.URL == "" {
		w.failStoryContent(job, item.StoryURL, "no article URL available")
		return
	}

	if strings.TrimSpace(item.RawContent) == "" {
		contentFn := contentFnFor(sourceName)
		if contentFn == nil {
			contentFn = w.fetchContent
		}
		raw, ferr := contentFn(item.URL)
		if ferr != nil {
			w.failStoryContent(job, item.StoryURL, fmt.Sprintf("fetch content: %v", ferr))
			return
		}
		item.RawContent = truncateContent(raw, w.cfg.FullContentMaxChars)
		if err := w.db.SaveStory(item, job.SourceID); err != nil {
			log.Printf("worker: failed to save raw content for %q: %v", item.StoryURL, err)
		}
	}

	if strings.TrimSpace(item.RawContent) == "" {
		w.failStoryContent(job, item.StoryURL, "no raw content available")
		return
	}

	pending := []model.Story{item}
	failures := recap.GenerateFullContents(w.provider, pending, 1, recap.FullContentOptions{
		MaxInputChars:  w.cfg.FullContentMaxChars,
		MaxOutputChars: w.cfg.FullContentMaxOutputChars,
	})
	switch {
	case len(failures) > 0:
		w.failStoryContent(job, item.StoryURL, failures[0].Err.Error())
	case strings.TrimSpace(pending[0].FullContentTui) == "":
		w.failStoryContent(job, item.StoryURL, "provider returned no content")
	default:
		if serr := w.db.SetStoryContentReady(item.StoryURL, pending[0].FullContentTui); serr != nil {
			w.failStoryContent(job, item.StoryURL, serr.Error())
		} else {
			w.emitStoryUpdated(job, item.StoryURL)
		}
	}
}

func (w *Worker) beginRegeneration(storyURL string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.regenerating == nil {
		w.regenerating = make(map[string]bool)
	}
	if w.regenerating[storyURL] {
		return false
	}
	w.regenerating[storyURL] = true
	return true
}

func (w *Worker) endRegeneration(storyURL string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.regenerating, storyURL)
}

func (w *Worker) isRegenerating(storyURL string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.regenerating[storyURL]
}

// sourceName resolves a source ID to its name for logging and prompt context.
func (w *Worker) sourceName(sourceID sql.NullInt64) string {
	if !sourceID.Valid {
		return ""
	}
	sources, err := w.db.GetSources(context.Background())
	if err != nil {
		log.Printf("worker: failed to resolve source %d: %v", sourceID.Int64, err)
		return ""
	}
	for _, src := range sources {
		if src.ID == sourceID.Int64 {
			return src.Name
		}
	}
	return ""
}

func sourceIDValue(id sql.NullInt64) int64 {
	if !id.Valid {
		return 0
	}
	return id.Int64
}

// failStoryContent records a content-generation failure for a story.
func (w *Worker) failStoryContent(job db.GetJobsRow, storyURL, reason string) {
	if storyURL == "" {
		return
	}
	if err := w.db.SetStoryContentFailed(storyURL, reason); err != nil {
		log.Printf("worker: failed to record content failure for %q: %v", storyURL, err)
	}
	w.emitStoryUpdated(job, storyURL)
}

// emitStoryUpdated lets the UI refresh an open detail view for the story.
func (w *Worker) emitStoryUpdated(job db.GetJobsRow, storyURL string) {
	w.emit(Event{
		SourceName: job.Name,
		State:      EventStoryUpdated,
		StoryURL:   storyURL,
	})
}

// truncateContent bounds the amount of article content sent to the LLM. The
// limit is measured in characters, not bytes, so the result stays valid UTF-8.
func truncateContent(content string, maxChars int) string {
	if maxChars <= 0 || len(content) <= maxChars {
		return content
	}

	runes := []rune(content)
	if len(runes) <= maxChars {
		return content
	}
	return string(runes[:maxChars])
}

func (w *Worker) failJob(job db.GetJobsRow, cause error) {
	now := time.Now()
	retry := int(job.RetryCount) + 1
	next := now.Add(backoffDelay(retry))

	log.Printf("worker: job %s failed (attempt %d): %v; retry at %s", job.Name, retry, cause, next.Format(time.RFC3339))

	if err := w.db.MarkJobFailed(context.Background(), db.MarkJobFailedParams{
		LastError:  sql.NullString{String: cause.Error(), Valid: true},
		RetryCount: int64(retry),
		NextRunAt:  next,
		UpdatedAt:  now,
		SourceID:   job.SourceID,
	}); err != nil {
		log.Printf("worker: failed to mark job failed for %s: %v", job.Name, err)
	}

	w.emit(Event{
		SourceName: job.Name,
		State:      EventFailed,
		Err:        cause.Error(),
		NextRun:    next,
	})
}

// Events returns a channel of completed refresh outcomes for the UI.
func (w *Worker) Events() <-chan Event { return w.events }

// emit publishes an event without ever blocking the worker.
func (w *Worker) emit(ev Event) {
	select {
	case w.events <- ev:
	default:
	}
}

// TriggerRefresh makes a source due immediately and wakes the scheduler.
func (w *Worker) TriggerRefresh(sourceName string) {
	now := time.Now()
	if err := w.db.RequeueJobByName(context.Background(), db.RequeueJobByNameParams{
		NextRunAt: now,
		UpdatedAt: now,
		Name:      sourceName,
	}); err != nil {
		log.Printf("worker: failed to trigger refresh for %s: %v", sourceName, err)
		return
	}

	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

// GetJobs returns a snapshot of all persisted jobs.
func (w *Worker) GetJobs() []Job {
	rows, err := w.db.GetJobs(context.Background())
	if err != nil {
		log.Printf("worker: failed to load jobs: %v", err)
		return nil
	}

	jobs := make([]Job, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, Job{
			SourceID:        row.SourceID,
			SourceName:      row.Name,
			State:           row.State,
			LastRun:         nullTime(row.LastRunAt),
			LastSuccess:     nullTime(row.LastSuccessAt),
			NextRun:         row.NextRunAt,
			LastError:       nullString(row.LastError),
			RetryCount:      int(row.RetryCount),
			RefreshInterval: time.Duration(row.RefreshInterval) * time.Second,
		})
	}
	return jobs
}

// GetJob returns the job for a source name.
func (w *Worker) GetJob(sourceName string) (Job, bool) {
	for _, job := range w.GetJobs() {
		if job.SourceName == sourceName {
			return job, true
		}
	}
	return Job{}, false
}

func (w *Worker) markRunning(sourceID int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running[sourceID] {
		return false
	}
	w.running[sourceID] = true
	return true
}

func (w *Worker) unmarkRunning(sourceID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.running, sourceID)
}

func fetchFnFor(name string) func(limit int) ([]model.Story, error) {
	for _, src := range DefaultSources {
		if src.Name == name {
			return src.FetchFn
		}
	}
	return nil
}

func contentFnFor(name string) func(url string) (string, error) {
	for _, src := range DefaultSources {
		if src.Name == name {
			return src.ContentFn
		}
	}
	return nil
}

func backoffDelay(retry int) time.Duration {
	if retry < 1 {
		retry = 1
	}
	if retry > 20 {
		return backoffMax
	}
	delay := backoffBase * time.Duration(int64(1)<<uint(retry-1))
	if delay <= 0 || delay > backoffMax {
		return backoffMax
	}
	return delay
}

func nullTime(v sql.NullTime) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return v.Time
}

func nullString(v sql.NullString) string {
	if !v.Valid {
		return ""
	}
	return v.String
}
