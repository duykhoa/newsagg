package db

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrateAddsContentStatusColumns(t *testing.T) {
	conn, err := sql.Open("sqlite", "file:migrate_test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Exec(`
		CREATE TABLE sources (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			last_refreshed_at DATETIME,
			refresh_interval INTEGER
		);
		CREATE TABLE stories (
			id INTEGER PRIMARY KEY,
			source_id INTEGER,
			title TEXT NOT NULL,
			url TEXT NOT NULL,
			story_url TEXT UNIQUE NOT NULL,
			points INTEGER,
			published_at DATETIME,
			raw_content TEXT,
			recap TEXT,
			full_content_tui TEXT
		);
		INSERT INTO stories (title, url, story_url, full_content_tui)
		VALUES ('old', 'https://example.com/old', 'https://example.com/old', 'existing content');
		INSERT INTO stories (title, url, story_url, recap)
		VALUES ('legacy-bad', 'https://example.com/bad', 'https://example.com/bad', 'Failed to generate summary: api down');
		INSERT INTO stories (title, url, story_url, recap)
		VALUES ('legacy-good', 'https://example.com/good', 'https://example.com/good', 'a real recap');
		INSERT INTO sources (name, refresh_interval) VALUES ('Hacker News', 14400);
	`); err != nil {
		t.Fatalf("create old schema: %v", err)
	}

	if err := Migrate(conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Running it again must be a no-op.
	if err := Migrate(conn); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	var status string
	if err := conn.QueryRow(`SELECT content_status FROM stories WHERE story_url = 'https://example.com/old'`).Scan(&status); err != nil {
		t.Fatalf("read status: %v", err)
	}
	if status != "ready" {
		t.Errorf("existing content status = %q, want ready", status)
	}

	var errorValue sql.NullString
	if err := conn.QueryRow(`SELECT content_error FROM stories WHERE story_url = 'https://example.com/old'`).Scan(&errorValue); err != nil {
		t.Fatalf("read error column: %v", err)
	}

	var recapStatus string
	var recapError sql.NullString
	if err := conn.QueryRow(`SELECT recap_status, recap_error FROM stories WHERE story_url = 'https://example.com/good'`).Scan(&recapStatus, &recapError); err != nil {
		t.Fatalf("read legacy recap status: %v", err)
	}
	if recapStatus != "ready" || recapError.Valid {
		t.Errorf("legacy good recap = status %q error %q, want ready with no error", recapStatus, recapError.String)
	}

	if err := conn.QueryRow(`SELECT recap_status, recap_error FROM stories WHERE story_url = 'https://example.com/bad'`).Scan(&recapStatus, &recapError); err != nil {
		t.Fatalf("read failed recap status: %v", err)
	}
	if recapStatus != "failed" || !recapError.Valid {
		t.Errorf("legacy failed recap = status %q error %q, want failed with an error", recapStatus, recapError.String)
	}

	if _, err := conn.Exec(`
		INSERT INTO stories (title, url, story_url) VALUES ('new', 'https://example.com/new', 'https://example.com/new')
	`); err != nil {
		t.Fatalf("insert new story: %v", err)
	}
	if err := conn.QueryRow(`SELECT content_status FROM stories WHERE story_url = 'https://example.com/new'`).Scan(&status); err != nil {
		t.Fatalf("read new status: %v", err)
	}
	if status != "pending" {
		t.Errorf("new story status = %q, want pending", status)
	}

	var category string
	if err := conn.QueryRow(`SELECT category FROM sources WHERE name = 'Hacker News'`).Scan(&category); err != nil {
		t.Fatalf("read source category: %v", err)
	}
	if category != "tech news" {
		t.Errorf("existing source category = %q, want tech news", category)
	}
}
