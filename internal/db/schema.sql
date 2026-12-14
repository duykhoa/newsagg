CREATE TABLE IF NOT EXISTS sources (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	category TEXT NOT NULL DEFAULT 'tech news',
	last_refreshed_at DATETIME,
	refresh_interval INTEGER
);

CREATE TABLE IF NOT EXISTS stories (
	id INTEGER PRIMARY KEY,
	source_id INTEGER,
	title TEXT NOT NULL,
	url TEXT NOT NULL,
	story_url TEXT UNIQUE NOT NULL,
	points INTEGER,
	published_at DATETIME,
	raw_content TEXT,
	recap TEXT,
	full_content_tui TEXT,
	content_status TEXT NOT NULL DEFAULT 'pending',
	content_error TEXT,
	content_attempts INTEGER NOT NULL DEFAULT 0,
	recap_status TEXT NOT NULL DEFAULT 'pending',
	recap_error TEXT,
	recap_attempts INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (source_id) REFERENCES sources(id)
);

CREATE INDEX IF NOT EXISTS idx_stories_source_id ON stories(source_id);

CREATE TABLE IF NOT EXISTS jobs (
	source_id INTEGER PRIMARY KEY REFERENCES sources(id),
	refresh_interval INTEGER NOT NULL,
	state TEXT NOT NULL DEFAULT 'idle',
	last_run_at DATETIME,
	last_success_at DATETIME,
	next_run_at DATETIME NOT NULL,
	last_error TEXT,
	retry_count INTEGER NOT NULL DEFAULT 0,
	updated_at DATETIME NOT NULL
);
