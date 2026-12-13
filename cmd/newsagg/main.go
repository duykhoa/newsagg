package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/model"
	"news-terminal/internal/recap"
	"news-terminal/internal/scraper"
	"news-terminal/internal/server"
	"news-terminal/internal/tui"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Printf("Error loading config, using defaults: %v", err)
	}

	conn, err := sql.Open("sqlite", cfg.DBName)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}
	defer conn.Close()

	schemaBytes, err := os.ReadFile("internal/db/schema.sql")
	if err != nil {
		log.Fatalf("Failed to read schema file: %v", err)
	}

	if _, err := conn.Exec(string(schemaBytes)); err != nil {
		log.Fatalf("Failed to apply database schema: %v", err)
	}

	dbInstance := db.NewDB(conn)
	srv := server.NewServer(dbInstance)

	// Create context that can be cancelled for graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Set up signal handling for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Println("Shutdown signal received, stopping...")
		cancel()
	}()

	// Stage 1: Initial startup sync
	sources, err := srv.GetSources(ctx)
	if err != nil || len(sources) == 0 {
		log.Println("Performing initial startup sync...")
		runInitialSync(dbInstance, cfg)
	}

	log.Println("Server ready with initial sync complete.")

	// Run TUI (blocking call)
	tuiApp := tui.NewTUI(srv)
	if err := tuiApp.Run(); err != nil {
		log.Fatalf("TUI error: %v", err)
	}

	log.Println("Shutdown complete.")
}

func runInitialSync(db *db.DB, cfg *config.Config) {
	syncSources := []struct {
		name    string
		fetchFn func(int) ([]model.Story, error)
	}{
		{"Hacker News", scraper.FetchHackerNews},
		{"Lobsters", scraper.FetchLobsters},
		{"TLDR", scraper.FetchTLDR},
	}

	provider, err := recap.NewProvider(cfg.Provider, cfg.OllamaEndpoint, cfg.OllamaModel, cfg.GeminiAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Printf("Failed to initialize LLM provider: %v", err)
	}

	for _, src := range syncSources {
		stories, err := src.fetchFn(cfg.BatchSize)
		if err != nil {
			log.Printf("Failed to fetch from %s: %v", src.name, err)
			continue
		}

		sourceID, err := db.UpsertSource(src.name, 14400)
		if err != nil {
			log.Printf("Failed to upsert source %s: %v", src.name, err)
			continue
		}

		// Generate summaries if provider is available
		if provider != nil {
			summaries, err := provider.GenerateSummaries(stories)
			if err != nil {
				log.Printf("Failed to generate summaries for %s: %v", src.name, err)
			} else {
				for i := range stories {
					if i < len(summaries) {
						stories[i].Recap = summaries[i]
					}
				}
			}
		}

		for _, s := range stories {
			if err := db.SaveStory(s, sourceID); err != nil {
				log.Printf("Failed to save story %s: %v", s.URL, err)
			}
		}
		_ = db.UpdateSourceRefreshTime(sourceID, time.Now())
		log.Printf("Initial sync completed for %s: %d stories", src.name, len(stories))
	}
}
