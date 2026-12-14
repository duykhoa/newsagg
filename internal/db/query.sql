-- name: UpsertSource :exec
INSERT INTO sources (name, category, refresh_interval) VALUES (?, ?, ?)
ON CONFLICT (name) DO UPDATE SET
	category = excluded.category,
	refresh_interval = excluded.refresh_interval;

-- name: GetSourceIDByName :one
SELECT id FROM sources WHERE name = ?;

-- name: UpdateSourceRefreshTime :exec
UPDATE sources SET last_refreshed_at = ? WHERE id = ?;

-- name: SaveStory :exec
INSERT INTO stories (source_id, title, url, story_url, points, published_at, raw_content, recap, full_content_tui)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (story_url) DO UPDATE SET
	points = excluded.points,
	published_at = COALESCE(excluded.published_at, stories.published_at),
	raw_content = COALESCE(excluded.raw_content, stories.raw_content),
	recap = COALESCE(excluded.recap, stories.recap),
	full_content_tui = COALESCE(excluded.full_content_tui, stories.full_content_tui);

-- name: MarkStoryGenerating :exec
UPDATE stories SET content_status = 'generating', content_error = NULL WHERE story_url = ?;

-- name: SetStoryContentReady :exec
UPDATE stories SET full_content_tui = ?, content_status = 'ready', content_error = NULL WHERE story_url = ?;

-- name: SetStoryContentFailed :exec
UPDATE stories SET content_status = 'failed', content_error = ?, content_attempts = content_attempts + 1 WHERE story_url = ?;

-- name: MarkStoryRecapGenerating :exec
UPDATE stories SET recap_status = 'generating', recap_error = NULL WHERE story_url = ?;

-- name: SetStoryRecapReady :exec
UPDATE stories SET recap = ?, recap_status = 'ready', recap_error = NULL WHERE story_url = ?;

-- name: SetStoryRecapFailed :exec
UPDATE stories SET recap_status = 'failed', recap_error = ?, recap_attempts = recap_attempts + 1 WHERE story_url = ?;

-- name: ResetStoryAttempts :exec
UPDATE stories SET content_attempts = 0, recap_attempts = 0 WHERE story_url = ?;

-- name: GetStoriesBySource :many
SELECT id, title, url, story_url, points, published_at, recap, full_content_tui, content_status, content_error, recap_status, recap_error FROM stories WHERE source_id = ? ORDER BY id DESC LIMIT ? OFFSET ?;

-- name: GetStoryGenerationStatesBySource :many
SELECT story_url, raw_content, full_content_tui, content_status, content_error, content_attempts,
	recap, recap_status, recap_error, recap_attempts
FROM stories WHERE source_id = ?;

-- name: GetSources :many
SELECT id, name, category, last_refreshed_at, refresh_interval FROM sources ORDER BY id;

-- name: GetStoryDetail :one
SELECT id, source_id, title, url, story_url, points, published_at, raw_content, recap, full_content_tui, content_status, content_error, content_attempts, recap_status, recap_error, recap_attempts FROM stories WHERE id = ?;

-- name: GetStoryByURL :one
SELECT id, source_id, title, url, story_url, points, published_at, raw_content, recap, full_content_tui, content_status, content_error, content_attempts, recap_status, recap_error, recap_attempts FROM stories WHERE story_url = ?;

-- name: SeedJob :exec
INSERT INTO jobs (source_id, refresh_interval, state, next_run_at, retry_count, updated_at)
VALUES (?, ?, 'idle', ?, 0, ?)
ON CONFLICT (source_id) DO UPDATE SET refresh_interval = excluded.refresh_interval;

-- name: GetJobs :many
SELECT j.source_id, s.name, j.refresh_interval, j.state, j.last_run_at, j.last_success_at, j.next_run_at, j.last_error, j.retry_count, j.updated_at
FROM jobs j
JOIN sources s ON s.id = j.source_id
ORDER BY s.id;

-- name: ClaimJob :execrows
UPDATE jobs SET state = 'running', last_run_at = ?, updated_at = ?
WHERE source_id = ? AND state <> 'running';

-- name: MarkJobSuccess :exec
UPDATE jobs SET state = 'success', last_error = NULL, retry_count = 0,
	last_success_at = ?, next_run_at = ?, updated_at = ?
WHERE source_id = ?;

-- name: MarkJobFailed :exec
UPDATE jobs SET state = 'failed', last_error = ?, retry_count = ?, next_run_at = ?, updated_at = ?
WHERE source_id = ?;

-- name: RequeueJobByName :exec
UPDATE jobs SET next_run_at = ?, updated_at = ?
WHERE source_id = (SELECT id FROM sources WHERE name = ?);

-- name: ResetInterruptedJobs :exec
UPDATE jobs SET state = 'failed', last_error = 'interrupted by shutdown', next_run_at = ?, updated_at = ?
WHERE state = 'running';
