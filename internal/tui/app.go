package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"news-terminal/internal/db"
	"news-terminal/internal/server"
	"news-terminal/internal/worker"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type TUI struct {
	app              *tview.Application
	server           *server.Server
	jobs             *worker.Worker
	ctx              context.Context
	cancel           context.CancelFunc
	selectedSourceID int64
	selectedRow      int
	sources          []db.Source
	listSourceIDs    []int64 // list row -> source ID; 0 marks a category header
	stories          []db.GetStoriesBySourceRow
	detailRow        db.Story
	list             *tview.List
	table            *tview.Table
	detailView       *tview.TextView
	pages            *tview.Pages
	flex             *tview.Flex
	focusLeft        bool // Track which pane has focus
	statusBar        *tview.TextView
	loading          bool
	detailCancel     context.CancelFunc
}

func NewTUI(srv *server.Server, jobs *worker.Worker) *TUI {
	ctx, cancel := context.WithCancel(context.Background())
	app := tview.NewApplication()
	return &TUI{
		app:    app,
		server: srv,
		jobs:   jobs,
		ctx:    ctx,
		cancel: cancel,
	}
}

func (t *TUI) Run() error {
	defer t.cancel()

	t.list = tview.NewList().
		ShowSecondaryText(false).
		SetUseStyleTags(true, false).
		SetSelectedFunc(func(index int, mainText string, secondaryText string, shortcut rune) {
			t.selectSource(index)
		})
	t.list.SetBorder(true).SetTitle(" Sources ")

	t.table = tview.NewTable().
		SetSelectable(true, false).
		SetFixed(1, 0)
	t.table.SetBorder(true).SetTitle(" Stories ")

	t.table.SetSelectedFunc(func(row, column int) {
		if row > 0 {
			t.selectedRow = row - 1
			t.loadDetail()
		}
	})

	t.detailView = tview.NewTextView().
		SetScrollable(true).
		SetWrap(true).
		SetDynamicColors(true)
	t.detailView.SetBorder(true).SetTitle(" Story Detail (Esc to go back, o to open URL, g to regenerate) ")

	t.statusBar = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignLeft)
	t.statusBar.SetText(" [yellow]q/Ctrl-C[white]: Quit  [yellow]Esc[white]: Back/Focus Sources  [yellow]r[white]: Refresh  [yellow]o[white]: Open URL ")

	t.flex = tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(tview.NewFlex().
			AddItem(t.list, 0, 1, true).
			AddItem(t.table, 0, 3, false), 0, 1, true).
		AddItem(t.statusBar, 1, 0, false)

	t.pages = tview.NewPages().
		AddPage("main", t.flex, true, true).
		AddPage("detail", t.detailView, true, false)

	t.app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyCtrlC:
			t.app.Stop()
			return nil
		case tcell.KeyEsc:
			name, _ := t.pages.GetFrontPage()
			if name == "detail" {
				t.stopDetailWatch()
				t.pages.SwitchToPage("main")
				t.app.SetFocus(t.table)
				return nil
			} else if name == "main" {
				if t.focusLeft {
					// Already on sources list, maybe nothing or toggle back?
				} else {
					t.toggleFocus()
					return nil
				}
			}
		}

		if event.Rune() == 'q' || event.Rune() == 'Q' {
			name, _ := t.pages.GetFrontPage()
			if name == "main" {
				t.app.Stop()
				return nil
			}
		}

		if event.Rune() == 'r' || event.Rune() == 'R' {
			name, _ := t.pages.GetFrontPage()
			if name == "main" {
				t.refreshSelectedSource()
				return nil
			}
		}

		if event.Rune() == 'o' || event.Rune() == 'O' {
			name, _ := t.pages.GetFrontPage()
			if name == "detail" && t.detailRow.Url != "" {
				exec.Command("xdg-open", t.detailRow.Url).Start()
				return nil
			}
		}

		if event.Rune() == 'g' || event.Rune() == 'G' {
			name, _ := t.pages.GetFrontPage()
			if name == "detail" {
				t.regenerateDetail()
				return nil
			}
		}

		return event
	})

	t.loadSources()

	if t.jobs != nil {
		go t.listenForEvents()
	}

	t.app.SetRoot(t.pages, true)
	return t.app.Run()
}

// listenForEvents turns worker refresh outcomes into in-TUI notifications and
// reloads the story list when the affected source is selected.
func (t *TUI) listenForEvents() {
	for {
		select {
		case <-t.ctx.Done():
			return
		case ev, ok := <-t.jobs.Events():
			if !ok {
				return
			}
			if t.ctx.Err() != nil {
				return
			}
			t.app.QueueUpdateDraw(func() {
				switch ev.State {
				case worker.EventSuccess:
					if ev.SourceName == t.selectedSourceName() {
						t.loadStories()
						return
					}
					t.setStatus(fmt.Sprintf("%s refreshed (%d stories)", ev.SourceName, ev.StoryCount))
				case worker.EventSaved:
					if ev.SourceName == t.selectedSourceName() {
						t.loadStories()
						return
					}
					t.setStatus(fmt.Sprintf("%s refreshed (%d stories)", ev.SourceName, ev.StoryCount))
				case worker.EventStoryUpdated:
					t.refreshDetailIfOpen(ev.StoryURL)
				case worker.EventFailed:
					t.setStatus(fmt.Sprintf("%s refresh failed: %s", ev.SourceName, ev.Err))
				}
			})
		}
	}
}

func (t *TUI) toggleFocus() {
	t.focusLeft = !t.focusLeft
	if t.focusLeft {
		t.app.SetFocus(t.list)
		t.list.SetBorderColor(tcell.ColorYellow)
		t.table.SetBorderColor(tcell.ColorWhite)
	} else {
		t.app.SetFocus(t.table)
		t.list.SetBorderColor(tcell.ColorWhite)
		t.table.SetBorderColor(tcell.ColorYellow)
	}
}

func (t *TUI) pageUp() {
	name, _ := t.pages.GetFrontPage()
	if name == "main" && !t.focusLeft {
		row, _ := t.table.GetSelection()
		newRow := row - 10
		if newRow < 1 {
			newRow = 1
		}
		t.table.Select(newRow, 0)
	}
}

func (t *TUI) pageDown() {
	name, _ := t.pages.GetFrontPage()
	if name == "main" && !t.focusLeft {
		row, _ := t.table.GetSelection()
		maxRow := len(t.stories) + 1 // +1 for header
		newRow := row + 10
		if newRow >= maxRow {
			newRow = maxRow - 1
		}
		t.table.Select(newRow, 0)
	}
}

func (t *TUI) loadSources() {
	t.setLoading(true)
	go func() {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		defer cancel()
		sources, err := t.server.GetSources(ctx)
		t.app.QueueUpdateDraw(func() {
			t.setLoading(false)
			if err != nil {
				t.setStatus(fmt.Sprintf("Error loading sources: %v", err))
				return
			}
			t.sources = sources
			t.list.Clear()
			t.listSourceIDs = nil

			categoryOrder := make([]string, 0)
			byCategory := make(map[string][]db.Source)
			for _, s := range sources {
				category := strings.TrimSpace(s.Category)
				if category == "" {
					category = "uncategorized"
				}
				if _, seen := byCategory[category]; !seen {
					categoryOrder = append(categoryOrder, category)
				}
				byCategory[category] = append(byCategory[category], s)
			}

			hnRow := -1
			for _, category := range categoryOrder {
				t.list.AddItem("[yellow::b]"+tview.Escape(strings.ToUpper(category))+"[-:-:-]", "", 0, nil)
				t.listSourceIDs = append(t.listSourceIDs, 0)
				for _, s := range byCategory[category] {
					t.list.AddItem("  "+tview.Escape(s.Name), "", 0, nil)
					t.listSourceIDs = append(t.listSourceIDs, s.ID)
					if strings.EqualFold(s.Name, "Hacker News") {
						hnRow = len(t.listSourceIDs) - 1
					}
				}
			}

			if len(sources) > 0 {
				targetIdx := t.firstSourceRow()
				if hnRow != -1 {
					targetIdx = hnRow
				}
				if targetIdx >= 0 {
					t.list.SetCurrentItem(targetIdx)
					t.selectedSourceID = t.listSourceIDs[targetIdx]
					t.loadStories()
				}
			}
			t.setStatus(fmt.Sprintf("Loaded %d sources", len(sources)))
		})
	}()
}

func (t *TUI) selectSource(row int) {
	if row < 0 || row >= len(t.listSourceIDs) {
		return
	}
	sourceID := t.listSourceIDs[row]
	if sourceID == 0 {
		// Category headers are separators. Selecting one jumps to the first
		// source below it instead of leaving the left pane in a dead state.
		next := t.nextSourceRow(row)
		if next < 0 {
			return
		}
		t.list.SetCurrentItem(next)
		t.selectSource(next)
		return
	}
	t.selectedSourceID = sourceID
	t.loadStories()
	t.app.SetFocus(t.table)
	t.focusLeft = false
	t.list.SetBorderColor(tcell.ColorWhite)
	t.table.SetBorderColor(tcell.ColorYellow)
}

func (t *TUI) firstSourceRow() int {
	for row, sourceID := range t.listSourceIDs {
		if sourceID != 0 {
			return row
		}
	}
	return -1
}

func (t *TUI) nextSourceRow(row int) int {
	for i := row + 1; i < len(t.listSourceIDs); i++ {
		if t.listSourceIDs[i] != 0 {
			return i
		}
	}
	return -1
}

func (t *TUI) selectedSourceName() string {
	for _, s := range t.sources {
		if s.ID == t.selectedSourceID {
			return s.Name
		}
	}
	return ""
}

// refreshSelectedSource triggers a refresh for the selected source and waits
// for it to finish before reloading the story list.
func (t *TUI) refreshSelectedSource() {
	if t.jobs == nil || t.selectedSourceID == 0 {
		return
	}

	name := t.selectedSourceName()
	if name == "" {
		return
	}

	job, ok := t.jobs.GetJob(name)
	if !ok {
		t.setStatus("No refresh job registered for this source")
		return
	}

	before := job.LastRun
	if job.IsRunning() {
		t.setStatus(fmt.Sprintf("%s refresh already running", name))
		t.waitForRefresh(name, true, before)
		return
	}

	t.jobs.TriggerRefresh(name)
	t.setStatus(fmt.Sprintf("Refreshing %s...", name))
	t.waitForRefresh(name, false, before)
}

// waitForRefresh polls the job state at a low frequency until the refresh
// triggered manually by the user has finished, then reloads the stories.
// This is a one-shot wait, not a background polling loop.
func (t *TUI) waitForRefresh(sourceName string, alreadyRunning bool, before time.Time) {
	go func() {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Minute)
		defer cancel()

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				t.app.QueueUpdateDraw(func() {
					t.setStatus("Refresh wait timed out - press r to reload")
				})
				return
			case <-ticker.C:
				job, ok := t.jobs.GetJob(sourceName)
				if !ok {
					return
				}

				if alreadyRunning {
					if !job.IsRunning() {
						t.finishRefresh(job)
						return
					}
					continue
				}

				if job.LastRun.After(before) && !job.IsRunning() {
					t.finishRefresh(job)
					return
				}
			}
		}
	}()
}

func (t *TUI) finishRefresh(job worker.Job) {
	t.app.QueueUpdateDraw(func() {
		if job.State == "failed" {
			t.setStatus(fmt.Sprintf("Refresh failed: %s", job.LastError))
		}
		t.loadStories()
	})
}

func (t *TUI) loadStories() {
	if t.selectedSourceID == 0 {
		return
	}
	t.setLoading(true)
	t.setStatus("Loading stories...")
	go func() {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		defer cancel()
		stories, err := t.server.GetStoriesBySource(ctx, t.selectedSourceID, 50, 0)
		t.app.QueueUpdateDraw(func() {
			t.setLoading(false)
			if err != nil {
				t.setStatus(fmt.Sprintf("Error loading stories: %v", err))
				return
			}
			t.stories = stories
			t.table.Clear()

			headers := []string{"Title", "Points", "Date"}
			for col, h := range headers {
				cell := tview.NewTableCell(h).
					SetTextColor(tcell.ColorYellow).
					SetSelectable(false).
					SetAlign(tview.AlignLeft)
				t.table.SetCell(0, col, cell)
			}

			for i, s := range t.stories {
				row := i + 1
				titleCell := tview.NewTableCell(s.Title).SetMaxWidth(80)
				t.table.SetCell(row, 0, titleCell)

				pointsStr := ""
				if s.Points.Valid {
					pointsStr = fmt.Sprintf("%d", s.Points.Int64)
				}
				pointsCell := tview.NewTableCell(pointsStr).SetAlign(tview.AlignRight)
				t.table.SetCell(row, 1, pointsCell)

				dateStr := ""
				if s.PublishedAt.Valid {
					dateStr = s.PublishedAt.Time.Format("01-02 15:04")
				}
				dateCell := tview.NewTableCell(dateStr)
				t.table.SetCell(row, 2, dateCell)
			}
			t.selectedRow = 0
			if len(t.stories) > 0 {
				t.table.Select(1, 0)
			}
			if len(stories) == 0 {
				t.setStatus("No stories yet - press r to refresh")
				return
			}
			t.setStatus(fmt.Sprintf("Loaded %d stories", len(stories)))
		})
	}()
}

func (t *TUI) loadDetail() {
	rowIdx, _ := t.table.GetSelection()
	storyIdx := rowIdx - 1
	if storyIdx < 0 || storyIdx >= len(t.stories) {
		return
	}
	row := t.stories[storyIdx]
	t.setLoading(true)
	t.setStatus("Loading detail...")
	go func() {
		ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
		defer cancel()
		detail, err := t.server.GetStoryDetail(ctx, row.ID)
		t.app.QueueUpdateDraw(func() {
			t.setLoading(false)
			if err != nil {
				t.setStatus(fmt.Sprintf("Error loading detail: %v", err))
				return
			}
			t.showDetail(detail)
			t.pages.SwitchToPage("detail")
			t.app.SetFocus(t.detailView)
			t.setStatus("Detail view - Esc to go back, o to open URL")
		})
	}()
}

// regenerateDetail retries the failed or missing generated content for the
// story currently open in the detail view.
func (t *TUI) regenerateDetail() {
	if t.jobs == nil {
		t.setStatus("Regeneration is unavailable")
		return
	}
	if t.detailRow.StoryUrl == "" {
		t.setStatus("Nothing to regenerate")
		return
	}

	if err := t.jobs.RegenerateStory(t.ctx, t.detailRow.StoryUrl); err != nil {
		if errors.Is(err, worker.ErrNothingToRegenerate) {
			t.setStatus("Nothing to regenerate")
		} else {
			t.setStatus(fmt.Sprintf("Regenerate failed: %v", err))
		}
		return
	}

	t.setStatus("Regenerating story...")
	t.watchDetail(t.detailRow.ID)
}

// showDetail renders a story in the detail view and starts polling while its
// full content is still being generated.
func (t *TUI) showDetail(detail db.Story) {
	t.stopDetailWatch()
	t.detailRow = detail
	t.detailView.SetText(t.renderDetail(detail))
	if !isTerminalStatus(detail.ContentStatus) || !isTerminalStatus(detail.RecapStatus) {
		t.watchDetail(detail.ID)
	}
}

func isTerminalStatus(status string) bool {
	return status == "ready" || status == "failed"
}

// watchDetail refreshes the open detail view until content generation finishes.
func (t *TUI) watchDetail(storyID int64) {
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Minute)
	t.detailCancel = cancel

	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reqCtx, reqCancel := context.WithTimeout(ctx, 5*time.Second)
				detail, err := t.server.GetStoryDetail(reqCtx, storyID)
				reqCancel()
				if err != nil {
					continue
				}

				terminal := isTerminalStatus(detail.ContentStatus) && isTerminalStatus(detail.RecapStatus)
				t.app.QueueUpdateDraw(func() {
					if t.detailRow.ID != storyID {
						return
					}
					if name, _ := t.pages.GetFrontPage(); name != "detail" {
						return
					}
					t.detailRow = detail
					t.detailView.SetText(t.renderDetail(detail))
				})
				if terminal {
					return
				}
			}
		}
	}()
}

func (t *TUI) stopDetailWatch() {
	if t.detailCancel != nil {
		t.detailCancel()
		t.detailCancel = nil
	}
}

// refreshDetailIfOpen reloads the detail view when the updated story is open.
func (t *TUI) refreshDetailIfOpen(storyURL string) {
	if name, _ := t.pages.GetFrontPage(); name != "detail" {
		return
	}
	if t.detailRow.StoryUrl != storyURL {
		return
	}

	storyID := t.detailRow.ID
	go func() {
		ctx, cancel := context.WithTimeout(t.ctx, 5*time.Second)
		defer cancel()
		detail, err := t.server.GetStoryDetail(ctx, storyID)
		if err != nil {
			return
		}
		t.app.QueueUpdateDraw(func() {
			if t.detailRow.ID != storyID {
				return
			}
			t.detailRow = detail
			t.detailView.SetText(t.renderDetail(detail))
		})
	}()
}

func (t *TUI) renderDetail(detail db.Story) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("[yellow]Title:[white] %s\n", detail.Title))
	if detail.Url != "" {
		sb.WriteString(fmt.Sprintf("[yellow]Post URL:[white] %s\n", detail.Url))
	}
	if detail.StoryUrl != "" {
		sb.WriteString(fmt.Sprintf("[yellow]Story URL:[white] %s\n", detail.StoryUrl))
	}
	if detail.Points.Valid {
		sb.WriteString(fmt.Sprintf("[yellow]Points:[white] %d\n", detail.Points.Int64))
	}
	if detail.PublishedAt.Valid {
		sb.WriteString(fmt.Sprintf("[yellow]Published:[white] %s\n", detail.PublishedAt.Time.Format("2006-01-02 15:04")))
	}

	sb.WriteString("\n[yellow]Recap:[white]\n")
	switch {
	case detail.RecapStatus == "failed":
		sb.WriteString("[red]Failed to generate recap[white]\n")
		if detail.RecapError.Valid && detail.RecapError.String != "" {
			sb.WriteString("[gray]" + tview.Escape(detail.RecapError.String) + "[white]\n")
		}
	case detail.RecapStatus == "generating":
		sb.WriteString("[yellow]Generating recap...[white]\n")
	case strings.TrimSpace(detail.Recap.String) != "":
		sb.WriteString(detail.Recap.String + "\n")
	default:
		sb.WriteString("[gray]Recap not generated yet[white]\n")
	}

	sb.WriteString("\n[yellow]Full Content:[white]\n")
	switch {
	case detail.ContentStatus == "failed":
		sb.WriteString("[red]Failed to generate content[white]\n")
		if detail.ContentError.Valid && detail.ContentError.String != "" {
			sb.WriteString("[gray]" + tview.Escape(detail.ContentError.String) + "[white]\n")
		}
	case detail.ContentStatus == "generating":
		sb.WriteString("[yellow]Generating content...[white]\n")
	case detail.ContentStatus == "ready" || detail.FullContentTui.String != "":
		sb.WriteString(detail.FullContentTui.String + "\n")
	default:
		sb.WriteString("[gray]Content not generated yet[white]\n")
	}

	return sb.String()
}

func (t *TUI) setLoading(loading bool) {
	t.loading = loading
	if loading {
		t.setStatus("Loading...")
	}
}

func (t *TUI) setStatus(msg string) {
	if t.statusBar != nil {
		t.statusBar.SetText(fmt.Sprintf(" %s  [gray](%s)[white]", msg, time.Now().Format("15:04")))
	}
}
