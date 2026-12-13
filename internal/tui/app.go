package tui

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"news-terminal/internal/db"
	"news-terminal/internal/server"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type TUI struct {
	app              *tview.Application
	server           *server.Server
	ctx              context.Context
	cancel           context.CancelFunc
	selectedSourceID int64
	selectedRow      int
	sources          []db.Source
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
}

func NewTUI(srv *server.Server) *TUI {
	ctx, cancel := context.WithCancel(context.Background())
	app := tview.NewApplication()
	return &TUI{
		app:    app,
		server: srv,
		ctx:    ctx,
		cancel: cancel,
	}
}

func (t *TUI) Run() error {
	t.list = tview.NewList().
		ShowSecondaryText(false).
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
	t.detailView.SetBorder(true).SetTitle(" Story Detail (Esc to go back, o to open URL) ")

	t.statusBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft)
	t.statusBar.SetText(" [yellow]q/Ctrl-C[white]: Quit  [yellow]Esc[white]: Back  [yellow]o[white]: Open URL ")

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
				t.pages.SwitchToPage("main")
				t.app.SetFocus(t.table)
				return nil
			}
		}

		if event.Rune() == 'q' || event.Rune() == 'Q' {
			name, _ := t.pages.GetFrontPage()
			if name == "main" {
				t.app.Stop()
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

		return event
	})

	t.loadSources()

	t.app.SetRoot(t.pages, true)
	return t.app.Run()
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
			for _, s := range t.sources {
				t.list.AddItem(s.Name, "", 0, nil)
			}
			if len(t.sources) > 0 {
				t.list.SetCurrentItem(0)
				t.selectedSourceID = t.sources[0].ID
				t.loadStories()
			}
			t.setStatus(fmt.Sprintf("Loaded %d sources", len(sources)))
		})
	}()
}

func (t *TUI) selectSource(idx int) {
	if idx < 0 || idx >= len(t.sources) {
		return
	}
	t.selectedSourceID = t.sources[idx].ID
	t.loadStories()
	t.app.SetFocus(t.table)
	t.focusLeft = false
	t.list.SetBorderColor(tcell.ColorWhite)
	t.table.SetBorderColor(tcell.ColorYellow)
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
			t.detailRow = detail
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
			sb.WriteString("\n[yellow]Recap:[white]\n" + detail.Recap.String + "\n\n")
			sb.WriteString("[yellow]Full Content:[white]\n" + detail.FullContentTui.String + "\n")

			t.detailView.SetText(sb.String())
			t.pages.SwitchToPage("detail")
			t.app.SetFocus(t.detailView)
			t.setStatus("Detail view - Esc to go back, o to open URL")
		})
	}()
}

func (t *TUI) setLoading(loading bool) {
	t.loading = loading
	if loading {
		t.setStatus("Loading...")
	}
}

func (t *TUI) setStatus(msg string) {
	if t.statusBar != nil {
		t.statusBar.SetText(fmt.Sprintf(" %s  [gray](%s)[white]", msg, time.Now().Format("15:04:05")))
	}
}
