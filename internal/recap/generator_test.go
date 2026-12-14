package recap

import (
	"errors"
	"fmt"
	"testing"

	"news-terminal/internal/model"
)

type fakeProvider struct {
	calls    [][]string
	failCall int // 1-based call number to fail; 0 never fails
}

func (f *fakeProvider) GenerateSummaries(stories []model.Story) ([]string, error) {
	return nil, nil
}

func (f *fakeProvider) GenerateFullContentsTUI(stories []model.Story) ([]string, error) {
	titles := make([]string, len(stories))
	for i, s := range stories {
		titles[i] = s.Title
	}
	f.calls = append(f.calls, titles)

	if f.failCall == len(f.calls) {
		return nil, errors.New("batch failed")
	}

	contents := make([]string, len(stories))
	for i, s := range stories {
		contents[i] = "content for " + s.Title
	}
	return contents, nil
}

func TestGenerateFullContentsBatches(t *testing.T) {
	stories := make([]model.Story, 5)
	for i := range stories {
		stories[i] = model.Story{Title: fmt.Sprintf("story-%d", i)}
	}

	provider := &fakeProvider{}
	if err := GenerateFullContents(provider, stories, 2); err != nil {
		t.Fatalf("GenerateFullContents: %v", err)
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
	stories := make([]model.Story, 5)
	for i := range stories {
		stories[i] = model.Story{Title: fmt.Sprintf("story-%d", i)}
	}

	provider := &fakeProvider{failCall: 2}
	err := GenerateFullContents(provider, stories, 2)
	if err == nil {
		t.Fatal("expected an error from the failed batch")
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
