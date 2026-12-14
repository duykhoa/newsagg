package recap

import (
	"fmt"

	"news-terminal/internal/model"
)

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

// GenerateFullContents cleans up full article content in batches, assigning the
// results to stories[i].FullContentTui. A failed batch leaves its stories
// without full content while the remaining batches still run. The first error
// encountered is returned after all batches have been attempted.
func GenerateFullContents(provider Provider, stories []model.Story, batchSize int) error {
	if batchSize <= 0 {
		batchSize = 3
	}

	var firstErr error
	for i := 0; i < len(stories); i += batchSize {
		end := i + batchSize
		if end > len(stories) {
			end = len(stories)
		}

		batch := stories[i:end]
		contents, err := provider.GenerateFullContentsTUI(batch)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("full content batch %d-%d: %w", i, end-1, err)
			}
			continue
		}

		for j, content := range contents {
			if i+j < len(stories) {
				stories[i+j].FullContentTui = content
			}
		}
	}

	return firstErr
}
