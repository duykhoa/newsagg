package worker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/model"
	"news-terminal/internal/recap"
	"news-terminal/internal/scraper"
)

// SourceDef describes a news source and how to fetch it.
type SourceDef struct {
	Name            string
	FetchFn         func(limit int) ([]model.Story, error)
	RefreshInterval time.Duration
}

// DefaultSources are the news sources the app refreshes from.
var DefaultSources = []SourceDef{
	{Name: "Hacker News", FetchFn: scraper.FetchHackerNews, RefreshInterval: 4 * time.Hour},
	{Name: "Lobsters", FetchFn: scraper.FetchLobsters, RefreshInterval: 4 * time.Hour},
	{Name: "TLDR", FetchFn: scraper.FetchTLDR, RefreshInterval: 4 * time.Hour},
}

// Worker manages multiple source workers.
type Worker struct {
	db       *db.DB
	cfg      *config.Config
	workers  []*SourceWorker
	provider recap.Provider
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func NewWorker(database *db.DB, cfg *config.Config) (*Worker, error) {
	provider, err := recap.NewProvider(cfg.Provider, cfg.OllamaEndpoint, cfg.OllamaModel, cfg.GeminiAPIKey, cfg.GeminiModel)
	if err != nil {
		return nil, err
	}

	return &Worker{
		db:       database,
		cfg:      cfg,
		provider: provider,
		stopCh:   make(chan struct{}),
	}, nil
}

// Start initializes and starts all source workers.
func (w *Worker) Start(ctx context.Context) error {
	for _, src := range DefaultSources {
		sourceID, err := w.db.UpsertSource(src.Name, int(src.RefreshInterval.Seconds()))
		if err != nil {
			log.Printf("Failed to upsert source %s: %v", src.Name, err)
			continue
		}

		sw := NewSourceWorker(
			src.Name,
			sourceID,
			src.RefreshInterval,
			w.db,
			w.cfg,
			src.FetchFn,
			w.provider,
		)
		w.workers = append(w.workers, sw)
		sw.Start(ctx)
	}

	return nil
}

// Stop gracefully stops all workers.
func (w *Worker) Stop() {
	for _, sw := range w.workers {
		sw.Stop()
	}
	w.wg.Wait()
}

// GetJobs returns the current state of all jobs.
func (w *Worker) GetJobs() []*Job {
	jobs := make([]*Job, len(w.workers))
	for i, sw := range w.workers {
		jobs[i] = sw.GetJob()
	}
	return jobs
}

// TriggerRefresh manually triggers a refresh for a specific source.
func (w *Worker) TriggerRefresh(sourceName string) {
	for _, sw := range w.workers {
		if sw.job.SourceName == sourceName {
			sw.job.mu.Lock()
			sw.job.NextRun = time.Now()
			sw.job.mu.Unlock()
			break
		}
	}
}

// SourceWorker handles fetching and processing for a single source.
type SourceWorker struct {
	job      *Job
	db       *db.DB
	cfg      *config.Config
	fetchFn  func(limit int) ([]model.Story, error)
	provider recap.Provider
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func NewSourceWorker(
	sourceName string,
	sourceID int64,
	refreshInterval time.Duration,
	database *db.DB,
	cfg *config.Config,
	fetchFn func(limit int) ([]model.Story, error),
	provider recap.Provider,
) *SourceWorker {
	return &SourceWorker{
		job:      NewJob(sourceName, sourceID, refreshInterval),
		db:       database,
		cfg:      cfg,
		fetchFn:  fetchFn,
		provider: provider,
		stopCh:   make(chan struct{}),
	}
}

func (sw *SourceWorker) Start(ctx context.Context) {
	sw.wg.Add(1)
	go sw.run(ctx)
}

func (sw *SourceWorker) Stop() {
	close(sw.stopCh)
	sw.wg.Wait()
}

func (sw *SourceWorker) GetJob() *Job {
	return sw.job
}

func (sw *SourceWorker) run(ctx context.Context) {
	defer sw.wg.Done()

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-sw.stopCh:
			return
		case <-ticker.C:
			if sw.job.CanRun() {
				sw.executeJob(ctx)
			}
		}
	}
}

func (sw *SourceWorker) executeJob(ctx context.Context) {
	sw.job.MarkRunning()

	stories, err := sw.fetchFn(sw.cfg.BatchSize)
	if err != nil {
		sw.job.MarkFailed(fmt.Errorf("fetch failed: %w", err))
		return
	}

	for _, story := range stories {
		select {
		case <-ctx.Done():
			sw.job.MarkFailed(errors.New("job cancelled"))
			return
		default:
		}

		if story.URL != "" {
			if raw, err := scraper.FetchRawContent(story.URL); err == nil {
				if tuiContent, err := sw.provider.GenerateFullContentTUI(story.Title, story.URL, raw); err == nil {
					story.FullContentTui = tuiContent
				}
			}
		}

		if err := sw.db.SaveStory(story, sw.job.SourceID); err != nil {
			sw.job.MarkFailed(fmt.Errorf("save story failed: %w", err))
			return
		}
	}

	if err := sw.db.UpdateSourceRefreshTime(sw.job.SourceID, time.Now()); err != nil {
		sw.job.MarkFailed(fmt.Errorf("update refresh time failed: %w", err))
		return
	}

	sw.job.MarkSuccess()
}

// Job is the state of a single source's refresh task.
type Job struct {
	SourceName      string
	SourceID        int64
	State           JobState
	Error           error
	LastRun         time.Time
	NextRun         time.Time
	RetryCount      int
	MaxRetries      int
	BackoffBase     time.Duration
	RefreshInterval time.Duration

	mu sync.RWMutex
}

type JobState int

const (
	StateIdle JobState = iota
	StateRunning
	StateSuccess
	StateFailed
)

func (s JobState) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateRunning:
		return "running"
	case StateSuccess:
		return "success"
	case StateFailed:
		return "failed"
	default:
		return "unknown"
	}
}

func NewJob(sourceName string, sourceID int64, refreshInterval time.Duration) *Job {
	return &Job{
		SourceName:      sourceName,
		SourceID:        sourceID,
		State:           StateIdle,
		MaxRetries:      3,
		BackoffBase:     5 * time.Second,
		RefreshInterval: refreshInterval,
		NextRun:         time.Now(),
	}
}

func (j *Job) GetState() JobState {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.State
}

func (j *Job) GetError() error {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.Error
}

func (j *Job) CanRun() bool {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.State != StateRunning && time.Now().After(j.NextRun)
}

func (j *Job) MarkRunning() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.State = StateRunning
	j.LastRun = time.Now()
}

func (j *Job) MarkSuccess() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.State = StateSuccess
	j.Error = nil
	j.RetryCount = 0
	j.NextRun = time.Now().Add(j.RefreshInterval)
}

func (j *Job) MarkFailed(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.State = StateFailed
	j.Error = err
	j.RetryCount++

	backoff := j.BackoffBase * time.Duration(1<<uint(j.RetryCount-1))
	if backoff > 5*time.Minute {
		backoff = 5 * time.Minute
	}
	j.NextRun = time.Now().Add(backoff)
}
