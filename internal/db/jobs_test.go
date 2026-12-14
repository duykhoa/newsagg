package db

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestDB(t *testing.T) *DB {
	t.Helper()

	conn, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { conn.Close() })

	schema, err := os.ReadFile("schema.sql")
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	if _, err := conn.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}

	return NewDB(conn)
}

func TestJobLifecycle(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()

	sourceID, err := database.UpsertSource("Hacker News", "tech news", 14400)
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	t0 := time.Now().Add(-time.Hour)
	if err := database.SeedJob(ctx, SeedJobParams{
		SourceID:        sourceID,
		RefreshInterval: 14400,
		NextRunAt:       t0,
		UpdatedAt:       t0,
	}); err != nil {
		t.Fatalf("seed job: %v", err)
	}

	jobs, err := database.GetJobs(ctx)
	if err != nil {
		t.Fatalf("get jobs: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	if jobs[0].State != "idle" {
		t.Fatalf("expected idle, got %q", jobs[0].State)
	}
	if diff := jobs[0].NextRunAt.Sub(t0); diff > time.Second || diff < -time.Second {
		t.Fatalf("next_run_at not persisted: got %v want %v", jobs[0].NextRunAt, t0)
	}

	// Re-seeding must keep the stored schedule and only update the interval.
	if err := database.SeedJob(ctx, SeedJobParams{
		SourceID:        sourceID,
		RefreshInterval: 7200,
		NextRunAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}); err != nil {
		t.Fatalf("re-seed job: %v", err)
	}
	jobs, _ = database.GetJobs(ctx)
	if diff := jobs[0].NextRunAt.Sub(t0); diff > time.Second || diff < -time.Second {
		t.Fatalf("re-seed changed next_run_at: got %v want %v", jobs[0].NextRunAt, t0)
	}
	if jobs[0].RefreshInterval != 7200 {
		t.Fatalf("expected interval 7200, got %d", jobs[0].RefreshInterval)
	}

	// Claim once, then a second claim must be rejected.
	now := time.Now()
	claimed, err := database.ClaimJob(ctx, ClaimJobParams{
		LastRunAt: sql.NullTime{Time: now, Valid: true},
		UpdatedAt: now,
		SourceID:  sourceID,
	})
	if err != nil || claimed != 1 {
		t.Fatalf("first claim: rows=%d err=%v", claimed, err)
	}
	claimed, err = database.ClaimJob(ctx, ClaimJobParams{
		LastRunAt: sql.NullTime{Time: now, Valid: true},
		UpdatedAt: now,
		SourceID:  sourceID,
	})
	if err != nil || claimed != 0 {
		t.Fatalf("second claim should be rejected: rows=%d err=%v", claimed, err)
	}

	jobs, _ = database.GetJobs(ctx)
	if jobs[0].State != "running" {
		t.Fatalf("expected running, got %q", jobs[0].State)
	}

	// Interrupted recovery.
	if err := database.ResetInterruptedJobs(ctx, ResetInterruptedJobsParams{
		NextRunAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("reset interrupted: %v", err)
	}
	jobs, _ = database.GetJobs(ctx)
	if jobs[0].State != "failed" {
		t.Fatalf("expected failed after reset, got %q", jobs[0].State)
	}

	// Success clears error/retries and schedules the next run.
	next := now.Add(4 * time.Hour)
	if err := database.MarkJobSuccess(ctx, MarkJobSuccessParams{
		LastSuccessAt: sql.NullTime{Time: now, Valid: true},
		NextRunAt:     next,
		UpdatedAt:     now,
		SourceID:      sourceID,
	}); err != nil {
		t.Fatalf("mark success: %v", err)
	}
	jobs, _ = database.GetJobs(ctx)
	if jobs[0].State != "success" || jobs[0].RetryCount != 0 || jobs[0].LastError.Valid {
		t.Fatalf("unexpected success state: %+v", jobs[0])
	}

	// Failure persists error, retry count and backoff schedule.
	failNext := now.Add(5 * time.Second)
	if err := database.MarkJobFailed(ctx, MarkJobFailedParams{
		LastError:  sql.NullString{String: "boom", Valid: true},
		RetryCount: 2,
		NextRunAt:  failNext,
		UpdatedAt:  now,
		SourceID:   sourceID,
	}); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	jobs, _ = database.GetJobs(ctx)
	if jobs[0].State != "failed" || jobs[0].RetryCount != 2 || jobs[0].LastError.String != "boom" {
		t.Fatalf("unexpected failure state: %+v", jobs[0])
	}

	// Manual trigger makes the job due immediately.
	trigger := time.Now()
	if err := database.RequeueJobByName(ctx, RequeueJobByNameParams{
		NextRunAt: trigger,
		UpdatedAt: trigger,
		Name:      "Hacker News",
	}); err != nil {
		t.Fatalf("requeue: %v", err)
	}
	jobs, _ = database.GetJobs(ctx)
	if jobs[0].NextRunAt.After(time.Now().Add(time.Second)) {
		t.Fatalf("job not due after trigger: %v", jobs[0].NextRunAt)
	}
}
