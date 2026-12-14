package tui

import (
	"database/sql"
	"strings"
	"testing"

	"news-terminal/internal/db"
)

func TestRenderDetailShowsRecapStatus(t *testing.T) {
	tui := &TUI{}

	generating := tui.renderDetail(db.Story{
		Title:       "A story",
		RecapStatus: "generating",
	})
	if !strings.Contains(generating, "Generating recap") {
		t.Errorf("generating recap detail missing status: %q", generating)
	}

	failed := tui.renderDetail(db.Story{
		Title:       "A story",
		RecapStatus: "failed",
		RecapError:  sql.NullString{String: "api down", Valid: true},
	})
	if !strings.Contains(failed, "Failed to generate recap") {
		t.Errorf("failed recap detail missing status: %q", failed)
	}
	if !strings.Contains(failed, "api down") {
		t.Errorf("failed recap detail missing reason: %q", failed)
	}

	ready := tui.renderDetail(db.Story{
		Title:       "A story",
		RecapStatus: "ready",
		Recap:       sql.NullString{String: "short recap", Valid: true},
	})
	if !strings.Contains(ready, "short recap") {
		t.Errorf("ready recap detail missing recap: %q", ready)
	}
}

func TestRenderDetailShowsContentStatus(t *testing.T) {
	tui := &TUI{}

	generating := tui.renderDetail(db.Story{
		Title:         "A story",
		ContentStatus: "generating",
	})
	if !strings.Contains(generating, "Generating content") {
		t.Errorf("generating detail missing status: %q", generating)
	}

	failed := tui.renderDetail(db.Story{
		Title:         "A story",
		ContentStatus: "failed",
		ContentError:  sql.NullString{String: "network error", Valid: true},
	})
	if !strings.Contains(failed, "Failed to generate content") {
		t.Errorf("failed detail missing status: %q", failed)
	}
	if !strings.Contains(failed, "network error") {
		t.Errorf("failed detail missing reason: %q", failed)
	}

	ready := tui.renderDetail(db.Story{
		Title:          "A story",
		ContentStatus:  "ready",
		FullContentTui: sql.NullString{String: "# Body", Valid: true},
	})
	if !strings.Contains(ready, "# Body") {
		t.Errorf("ready detail missing content: %q", ready)
	}
}
