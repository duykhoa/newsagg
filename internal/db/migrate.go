package db

import (
	"database/sql"
	"fmt"
)

// Migrate applies additive schema changes that CREATE TABLE IF NOT EXISTS
// cannot apply to databases created before the columns existed.
func Migrate(conn *sql.DB) error {
	columns := []struct {
		table string
		name  string
		decl  string
	}{
		{"stories", "content_status", "TEXT NOT NULL DEFAULT 'pending'"},
		{"stories", "content_error", "TEXT"},
		{"stories", "content_attempts", "INTEGER NOT NULL DEFAULT 0"},
		{"stories", "recap_status", "TEXT NOT NULL DEFAULT 'pending'"},
		{"stories", "recap_error", "TEXT"},
		{"stories", "recap_attempts", "INTEGER NOT NULL DEFAULT 0"},
		{"sources", "category", "TEXT NOT NULL DEFAULT 'tech news'"},
	}

	for _, col := range columns {
		exists, err := columnExists(conn, col.table, col.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		stmt := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", col.table, col.name, col.decl)
		if _, err := conn.Exec(stmt); err != nil {
			return fmt.Errorf("add %s.%s: %w", col.table, col.name, err)
		}
	}

	// Stories that already had generated content predate the status column.
	if _, err := conn.Exec(`
		UPDATE stories SET content_status = 'ready'
		WHERE (content_status IS NULL OR content_status = 'pending')
			AND full_content_tui IS NOT NULL AND full_content_tui != ''
	`); err != nil {
		return fmt.Errorf("backfill content status: %w", err)
	}

	// Recaps predate recap_status. Older failures were stored as recap text, so
	// recognize that prefix and record them as failed instead of ready.
	if _, err := conn.Exec(`
		UPDATE stories SET recap_status = 'failed', recap_error = recap
		WHERE (recap_status IS NULL OR recap_status = 'pending')
			AND recap LIKE 'Failed to generate summary:%'
	`); err != nil {
		return fmt.Errorf("backfill failed recap status: %w", err)
	}
	if _, err := conn.Exec(`
		UPDATE stories SET recap_status = 'ready'
		WHERE (recap_status IS NULL OR recap_status = 'pending')
			AND recap IS NOT NULL AND recap != ''
			AND recap NOT LIKE 'Failed to generate summary:%'
	`); err != nil {
		return fmt.Errorf("backfill recap status: %w", err)
	}

	return nil
}

func columnExists(conn *sql.DB, table, column string) (bool, error) {
	rows, err := conn.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, fmt.Errorf("inspect %s columns: %w", table, err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			ctype      string
			notNull    int
			defaultV   sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &defaultV, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
