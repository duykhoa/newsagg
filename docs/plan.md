# News-Terminal Architecture & Implementation Plan

This document outlines the detailed 3-stage plan for structuring the `news-terminal` application into a robust concurrent architecture. It covers the server layer, initial startup synchronization, source-isolated background workers with job status tracking and task queues, resilient LLM pipelines, and the TUI interface, along with technical patterns, file structures, protocols, and testing strategies.

## Stage 1: Server and Initial Startup Sync

### 1.1 Server Layer & File Structure
- **File Structure:** Create `internal/server/server.go` to house the query service wrapping `db.DB`.
- **Pattern & Protocol:** Implement a clean service pattern acting as the direct protocol boundary for the TUI. Expose thread-safe methods such as `GetSources()`, `GetStoriesBySource(sourceID int64, limit, offset int64)`, and `GetStoryDetail(storyID int64)`.
- **Testing:** Add unit tests in `internal/server/server_test.go` using a temporary SQLite database to verify queries.

### 1.2 Initial Startup Sync
- **Implementation:** Inside `main.go`, check if any sources in the database lack a `last_refreshed_at` timestamp.
- **Synchronous Execution:** If empty, synchronously fetch from all sources (Hacker News, Lobsters, TLDR), run resilient LLM batch processing, persist to the database, and set initial refresh times before starting background routines.
- **Testing:** Verify startup sync behavior with integration tests.

## Stage 2: Background Worker Goroutines, Job Queues, & Resilient Pipelines

### 2.1 Source-Isolated Workers & Job Tracking (`internal/worker/job.go`, `internal/worker/worker.go`)
- **File Structure:** Implement job state models (`StateIdle`, `StateRunning`, `StateSuccess`, `StateFailed`) and dedicated task queues per source.
- **Pattern & Protocol:** Use buffered Go channels or task dispatchers where each source (Hacker News, Lobsters, TLDR) has an isolated worker routine. 
- **Job Status & Retries:** Track execution statuses, last errors, and timestamps per source task. If a specific source sync fails, it records `StateFailed`, isolates the error, and schedules a backoff retry without impacting other sources.
- **Resilient LLM Pipeline:** Separate content fetching and LLM summarization/cleanup into dedicated pipeline stages with fallback error handling.
- **Testing:** Add unit tests in `internal/worker/worker_test.go` mocking scrapers, LLM providers, and verifying queue dispatch/retry logic.

## Stage 3: TUI Goroutine & Concurrency Orchestration

### 3.1 TUI Integration & File Structure
- **File Structure:** Organize TUI code under an `internal/tui/` directory (e.g., `internal/tui/app.go`).
- **Pattern & Protocol:** Run the TUI interface within its own goroutine or main application thread as required by the chosen TUI framework (e.g., BubbleTea). Communicate with the server layer via direct method calls or message passing channels.
- **Testing:** Use component testing and model unit tests for the TUI rendering and event handling logic.

### 3.2 Orchestration & Lifecycle Management
- **Main Wiring (`main.go`):** 
  1. Load config and initialize SQLite database.
  2. Run Stage 1 startup check and potential initial sync.
  3. Instantiate the Server and Source-Isolated Background Workers with Job Queues.
  4. Spawn the Background Workers and TUI inside separate goroutines.
- **Graceful Shutdown:** Implement signal handling (`SIGINT`, `SIGTERM`) using `os.Signal` and `context.WithCancel` to gracefully shut down the workers, server, and TUI without data loss or connection leaks.

### 3.3 Detailed TUI Implementation

- **Screen Layout**: The TUI uses a `tview.Pages` root to manage two main views: the main dashboard and the post detail view. The main dashboard is a `tview.Flex` split into two panes: a left `tview.List` showing source names, and a right `tview.Table` displaying posts for the selected source. The detail view is a full‑screen `tview.TextView` with two clickable link `tview.TextView` elements for the original post URL and story page.

- **Keystroke Logic**: Global shortcuts include `q`/`Ctrl‑C` to quit, `Esc` to return to the main screen, `Tab`/`←` to move focus between panes, `Enter` to open a post’s detail view, `O` (Shift‑O) to open the post’s original URL, arrow keys/`j`/`k` to scroll the post list, and `PageUp`/`PageDown` for paging. The UI updates the list asynchronously when a source is selected, fetching posts via `srv.GetStoriesBySource`.

- **Server Communication**: The TUI never holds a persistent connection; it requests data on demand through thin wrapper methods in the server (e.g., `GetSources`, `GetStoriesBySource`, `GetStoryDetail`). These calls are made synchronously on the UI thread; if needed they can be wrapped in a goroutine with a channel to avoid blocking the UI.

- **Component Placement**: The left pane occupies ~20 % of the terminal width and is anchored to the left side of the Flex container. The right pane expands to fill the remaining width and contains columns for title, points, recap, and date. The detail pane replaces the Flex container, centering the content view and placing the link views below it.

These features are hold for future iteration

- **Search**: A search input can be added at the top of the left pane. Typing filters the source list; the right pane automatically refreshes to show only posts from the selected source(s). The search term is stored in a variable read each time the list is rebuilt.

- **Pagination**: The right‑pane list is paginated automatically by `tview`. An optional “Page X of Y” label can be displayed at the bottom for user awareness. Users can also jump to a specific page via a numeric entry if desired.

- **Saving a Post**: The current UI does not provide an in‑app save action because posts are already persisted in the database. If a “bookmark” feature is desired, a small star icon can be added next to each row; clicking it toggles a saved flag and triggers a server call such as `srv.SavePost` (to be implemented).

