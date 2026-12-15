package recap

import (
	"errors"
	"fmt"
	"testing"

	"news-terminal/internal/model"
)

type fakeProvider struct {
	calls   [][]string
	opts    []FullContentOptions
	respond func(stories []model.Story, opts FullContentOptions, call int) ([]string, error)
}

func (f *fakeProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	return nil, nil
}

func (f *fakeProvider) GenerateFullContentsTUI(stories []model.Story, opts FullContentOptions) ([]string, error) {
	titles := make([]string, len(stories))
	for i, s := range stories {
		titles[i] = s.Title
	}
	f.calls = append(f.calls, titles)
	f.opts = append(f.opts, opts)

	call := len(f.calls)
	if f.respond != nil {
		return f.respond(stories, opts, call)
	}

	contents := make([]string, len(stories))
	for i, s := range stories {
		contents[i] = "content for " + s.Title
	}
	return contents, nil
}

func makeStories(n int) []model.Story {
	stories := make([]model.Story, n)
	for i := range stories {
		stories[i] = model.Story{Title: fmt.Sprintf("story-%d", i), StoryURL: fmt.Sprintf("url-%d", i)}
	}
	return stories
}

func TestGenerateFullContentsBatches(t *testing.T) {
	stories := makeStories(5)

	provider := &fakeProvider{}
	failures := GenerateFullContents(provider, stories, 2, FullContentOptions{MaxInputChars: 100})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}

	if len(provider.calls) != 3 {
		t.Fatalf("expected 3 batches, got %d", len(provider.calls))
	}
	wantSizes := []int{2, 2, 1}
	for i, want := range wantSizes {
		if len(provider.calls[i]) != want {
			t.Errorf("batch %d size = %d, want %d", i, len(provider.calls[i]), want)
		}
	}

	for i, story := range stories {
		want := fmt.Sprintf("content for story-%d", i)
		if story.FullContentTui != want {
			t.Errorf("story %d content = %q, want %q", i, story.FullContentTui, want)
		}
	}
}

func TestGenerateFullContentsContinuesAfterFailedBatch(t *testing.T) {
	stories := makeStories(5)

	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		if call == 2 {
			return nil, errors.New("batch failed")
		}
		out := make([]string, len(stories))
		for i, s := range stories {
			out[i] = "content for " + s.Title
		}
		return out, nil
	}}
	failures := GenerateFullContents(provider, stories, 2, FullContentOptions{})
	if len(failures) != 2 {
		t.Fatalf("expected 2 story failures, got %d", len(failures))
	}

	if stories[0].FullContentTui == "" || stories[1].FullContentTui == "" {
		t.Error("expected first batch to be assigned")
	}
	if stories[2].FullContentTui != "" || stories[3].FullContentTui != "" {
		t.Error("expected failed batch to be left empty")
	}
	if stories[4].FullContentTui == "" {
		t.Error("expected final batch to still run")
	}
}

func TestGenerateFullContentsSplitsTruncatedBatchAndFallsBackToPlainText(t *testing.T) {
	stories := makeStories(3)
	stories[1].Title = "bad"

	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		for _, s := range stories {
			if s.Title == "bad" && !opts.PlainText {
				return []string{"partial"}, &ParseError{
					Kind:    ParseTruncated,
					Err:     errors.New("truncated"),
					Partial: []string{},
				}
			}
		}
		out := make([]string, len(stories))
		for i, s := range stories {
			out[i] = "content for " + s.Title
		}
		return out, nil
	}}

	failures := GenerateFullContents(provider, stories, 3, FullContentOptions{MaxInputChars: 100})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	for i, story := range stories {
		if story.FullContentTui == "" {
			t.Errorf("story %d has no content", i)
		}
	}

	if len(provider.calls) < 4 {
		t.Fatalf("expected splitting and plain fallback calls, got %d: %#v", len(provider.calls), provider.calls)
	}
	plainSeen := false
	for _, opts := range provider.opts {
		if opts.PlainText {
			plainSeen = true
			if opts.MaxInputChars != 50 {
				t.Errorf("plain fallback input budget = %d, want 50", opts.MaxInputChars)
			}
		}
	}
	if !plainSeen {
		t.Error("expected plain-text fallback to be attempted")
	}
}

func TestGenerateFullContentsPartialSalvageKeepsCompletedItems(t *testing.T) {
	stories := makeStories(3)
	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		if call == 1 {
			return []string{"content for story-0"}, &ParseError{
				Kind:    ParseTruncated,
				Err:     errors.New("truncated"),
				Partial: []string{"content for story-0"},
			}
		}
		out := make([]string, len(stories))
		for i, s := range stories {
			out[i] = "content for " + s.Title
		}
		return out, nil
	}}

	failures := GenerateFullContents(provider, stories, 3, FullContentOptions{MaxInputChars: 100})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if len(provider.calls) != 2 {
		t.Fatalf("expected salvage + one retry, got %d calls", len(provider.calls))
	}
	if got := provider.calls[1]; len(got) != 2 || got[0] != "story-1" || got[1] != "story-2" {
		t.Errorf("retry batch = %#v, want story-1 and story-2", got)
	}
	for i, story := range stories {
		if story.FullContentTui == "" {
			t.Errorf("story %d has no content", i)
		}
	}
}

func TestGenerateFullContentsMarksOnlyPermanentlyFailedStory(t *testing.T) {
	stories := makeStories(2)
	stories[1].Title = "bad"
	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		for _, s := range stories {
			if s.Title == "bad" {
				return nil, &ParseError{Kind: ParseInvalidJSON, Err: errors.New("always bad")}
			}
		}
		out := make([]string, len(stories))
		for i, s := range stories {
			out[i] = "content for " + s.Title
		}
		return out, nil
	}}

	failures := GenerateFullContents(provider, stories, 2, FullContentOptions{MaxInputChars: 100})
	if len(failures) != 1 {
		t.Fatalf("expected 1 failure, got %d: %v", len(failures), failures)
	}
	if failures[0].Index != 1 || failures[0].StoryURL != "url-1" {
		t.Errorf("failure = %+v, want story index 1", failures[0])
	}
	if stories[0].FullContentTui == "" {
		t.Error("good story should still have content")
	}
	if stories[1].FullContentTui != "" {
		t.Error("bad story should have no content")
	}
}

func TestGenerateFullContentsRetriesTransientErrors(t *testing.T) {
	oldDelay := transientRetryDelay
	transientRetryDelay = 0
	t.Cleanup(func() { transientRetryDelay = oldDelay })

	stories := makeStories(1)
	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		if call == 1 {
			return nil, fmt.Errorf("%w: rate limited", ErrTransient)
		}
		return []string{"recovered"}, nil
	}}

	failures := GenerateFullContents(provider, stories, 1, FullContentOptions{})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if len(provider.calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(provider.calls))
	}
	if stories[0].FullContentTui != "recovered" {
		t.Errorf("content = %q, want recovered", stories[0].FullContentTui)
	}
}

func TestGenerateFullContentsIgnoresEmptyPartialSalvage(t *testing.T) {
	stories := makeStories(1)
	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		if call == 1 {
			return []string{""}, &ParseError{Kind: ParseTruncated, Err: errors.New("truncated"), Partial: []string{""}}
		}
		return []string{"recovered"}, nil
	}}

	failures := GenerateFullContents(provider, stories, 1, FullContentOptions{MaxInputChars: 100})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if len(provider.calls) != 2 || !provider.opts[1].PlainText {
		t.Fatalf("calls = %#v opts = %#v, want one plain-text fallback", provider.calls, provider.opts)
	}
}

func TestInputBudgetTiers(t *testing.T) {
	got := inputBudgetTiers(20000)
	want := []int{20000, 10000, 5000}
	if len(got) != len(want) {
		t.Fatalf("tiers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tiers = %v, want %v", got, want)
		}
	}
	if got := inputBudgetTiers(0); len(got) != 1 || got[0] != 0 {
		t.Fatalf("unlimited tiers = %v, want [0]", got)
	}
}

func TestGenerateFullContentsTruncatesOutput(t *testing.T) {
	stories := makeStories(1)
	provider := &fakeProvider{respond: func(stories []model.Story, opts FullContentOptions, call int) ([]string, error) {
		return []string{"123456789012345"}, nil
	}}

	failures := GenerateFullContents(provider, stories, 1, FullContentOptions{MaxOutputChars: 5})
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if stories[0].FullContentTui != "12345" {
		t.Errorf("content = %q, want truncated output", stories[0].FullContentTui)
	}
}
