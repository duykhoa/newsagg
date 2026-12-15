package recap

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"news-terminal/internal/model"
)

const (
	// maxTransientRetries is how many extra times a transient request error is
	// retried inside the state machine before the story is left for the
	// worker's later retry cycle.
	maxTransientRetries = 2
	maxInputBudgetTiers = 3
)

var transientRetryDelay = 250 * time.Millisecond

func GenerateSummaries(providerName string, ollamaEndpoint, ollamaModel string, geminiAPIKey, geminiModel string, stories []model.Story, batchSize int) error {
	provider, err := NewProvider(providerName, ollamaEndpoint, ollamaModel, geminiAPIKey, geminiModel)
	if err != nil {
		return err
	}

	if batchSize <= 0 {
		batchSize = 25
	}

	for i := 0; i < len(stories); i += batchSize {
		end := i + batchSize
		if end > len(stories) {
			end = len(stories)
		}

		batch := stories[i:end]
		summaries, err := provider.GenerateSummaries(batch)
		if err != nil {
			for j := i; j < end; j++ {
				stories[j].Recap = "Failed to generate summary: " + err.Error()
			}
			continue
		}

		for j, summary := range summaries {
			if i+j < len(stories) {
				stories[i+j].Recap = summary
			}
		}
	}

	return nil
}

// StoryFailure records why full content could not be generated for one story.
type StoryFailure struct {
	Index    int
	StoryURL string
	Err      error
}

type contentTask struct {
	indices          []int
	budgetTier       int
	plainText        bool
	transientRetries int
}

// GenerateFullContents cleans up full article content, assigning results to
// stories[i].FullContentTui. It runs a bounded state machine over batches:
//
//	success                         -> assigned
//	malformed/truncated/blocked:
//	    batch > 1                   -> split in half and retry
//	    single story, JSON mode     -> retry as plain Markdown with smaller input
//	    single story, plain mode    -> shrink input again, then fail that story
//	transient request error         -> retry a few times, then fail that story
//	other fatal request error       -> fail that story/batch
//
// Complete leading items salvaged from a malformed array are kept and only the
// remaining stories are retried. Only stories that exhaust all fallbacks are
// returned as failures; successful stories in the same batch are still kept.
func GenerateFullContents(provider Provider, stories []model.Story, batchSize int, opts FullContentOptions) []StoryFailure {
	if batchSize <= 0 {
		batchSize = 3
	}

	budgets := inputBudgetTiers(opts.MaxInputChars)
	var queue []contentTask
	for i := 0; i < len(stories); i += batchSize {
		end := i + batchSize
		if end > len(stories) {
			end = len(stories)
		}
		indices := make([]int, 0, end-i)
		for j := i; j < end; j++ {
			indices = append(indices, j)
		}
		queue = append(queue, contentTask{indices: indices})
	}

	var failures []StoryFailure
	for len(queue) > 0 {
		task := queue[0]
		queue = queue[1:]

		budget := budgets[task.budgetTier]
		batch := make([]model.Story, len(task.indices))
		for k, idx := range task.indices {
			batch[k] = stories[idx]
			batch[k].RawContent = truncateText(batch[k].RawContent, budget)
		}

		callOpts := opts
		callOpts.PlainText = task.plainText
		callOpts.MaxInputChars = budget

		contents, err := provider.GenerateFullContentsTUI(batch, callOpts)
		if err == nil {
			var missing []int
			for k, idx := range task.indices {
				if k < len(contents) && strings.TrimSpace(contents[k]) != "" {
					stories[idx].FullContentTui = truncateText(contents[k], opts.MaxOutputChars)
				} else {
					missing = append(missing, idx)
				}
			}
			// Missing/empty items from an otherwise successful batch are
			// retried individually via the plain-text fallback.
			for _, idx := range missing {
				queue = append(queue, contentTask{
					indices:    []int{idx},
					budgetTier: nextTier(task.budgetTier, len(budgets)),
					plainText:  true,
				})
			}
			continue
		}

		// Keep complete leading items recovered from a malformed response.
		if partial := ParsePartial(err); len(partial) > 0 && !task.plainText {
			assigned := 0
			for assigned < len(task.indices) && assigned < len(partial) {
				if strings.TrimSpace(partial[assigned]) == "" {
					break
				}
				assigned++
			}
			if assigned > 0 {
				for k := 0; k < assigned; k++ {
					idx := task.indices[k]
					stories[idx].FullContentTui = truncateText(partial[k], opts.MaxOutputChars)
				}
				if remaining := task.indices[assigned:]; len(remaining) > 0 {
					queue = append(queue, contentTask{
						indices:    append([]int(nil), remaining...),
						budgetTier: task.budgetTier,
					})
				}
				continue
			}
		}

		if errors.Is(err, ErrTransient) {
			if task.transientRetries < maxTransientRetries {
				task.transientRetries++
				if transientRetryDelay > 0 {
					time.Sleep(transientRetryDelay * time.Duration(1<<(task.transientRetries-1)))
				}
				queue = append(queue, task)
				continue
			}
			failures = appendFailures(failures, task.indices, stories, err)
			continue
		}

		var parseErr *ParseError
		malformed := errors.As(err, &parseErr) || errors.Is(err, ErrBlocked)
		if !malformed {
			// Configuration/auth errors will not be fixed by splitting.
			failures = appendFailures(failures, task.indices, stories, err)
			continue
		}

		if len(task.indices) > 1 && !task.plainText {
			mid := len(task.indices) / 2
			queue = append(queue,
				contentTask{indices: append([]int(nil), task.indices[:mid]...), budgetTier: task.budgetTier},
				contentTask{indices: append([]int(nil), task.indices[mid:]...), budgetTier: task.budgetTier},
			)
			continue
		}

		if next, ok := advanceSingle(task, len(budgets)); ok {
			queue = append(queue, next)
			continue
		}

		failures = appendFailures(failures, task.indices, stories, err)
	}

	return failures
}

func appendFailures(failures []StoryFailure, indices []int, stories []model.Story, err error) []StoryFailure {
	for _, idx := range indices {
		failures = append(failures, StoryFailure{
			Index:    idx,
			StoryURL: stories[idx].StoryURL,
			Err:      fmt.Errorf("full content: %w", err),
		})
	}
	return failures
}

// advanceSingle moves a single-story task to its next fallback, or reports
// that no fallbacks remain.
func advanceSingle(task contentTask, tiers int) (contentTask, bool) {
	if !task.plainText {
		task.plainText = true
		task.budgetTier = nextTier(task.budgetTier, tiers)
		task.transientRetries = 0
		return task, true
	}
	if task.budgetTier+1 < tiers {
		task.budgetTier++
		task.transientRetries = 0
		return task, true
	}
	return task, false
}

func nextTier(current, tiers int) int {
	if tiers <= 0 {
		return 0
	}
	if current+1 >= tiers {
		return tiers - 1
	}
	return current + 1
}

// inputBudgetTiers produces a short descending list of input limits, e.g.
// 20000 -> [20000, 10000, 5000]. A non-positive max disables truncation.
func inputBudgetTiers(max int) []int {
	if max <= 0 {
		return []int{0}
	}
	tiers := []int{max}
	cur := max
	for len(tiers) < maxInputBudgetTiers && cur > 1 {
		cur /= 2
		if cur < 1 {
			cur = 1
		}
		if cur == tiers[len(tiers)-1] {
			break
		}
		tiers = append(tiers, cur)
	}
	return tiers
}

// truncateText bounds text to maxChars runes. A non-positive limit leaves the
// text unchanged.
func truncateText(text string, maxChars int) string {
	if maxChars <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxChars {
		return text
	}
	return string(runes[:maxChars])
}
