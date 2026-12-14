package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	_ "modernc.org/sqlite"

	"news-terminal/internal/config"
	"news-terminal/internal/db"
	"news-terminal/internal/server"
	"news-terminal/internal/tui"
	"news-terminal/internal/worker"
)

func main() {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Printf("Error loading config, using defaults: %v", err)
	}

	// The TUI owns the terminal once it starts, so stdlib logging (including the
	// worker's refresh messages) must not write to stderr or it paints over the
	// screen. Send it to a file instead.
	if cfg.LogFile != "" {
		logFile, ferr := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if ferr != nil {
			log.Printf("Failed to open log file %s, logging to stderr: %v", cfg.LogFile, ferr)
		} else {
			defer logFile.Close()
			log.SetOutput(logFile)
			fmt.Fprintf(os.Stderr, "Logging to %s\n", cfg.LogFile)
		}
	}

	// busy_timeout + WAL let the background worker write while the TUI reads.
	dsn := "file:" + cfg.DBName + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	conn, err := sql.Open("sqlite", dsn)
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

	if err := db.Migrate(conn); err != nil {
		log.Fatalf("Failed to migrate database: %v", err)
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

	// Start the background scheduler. Existing jobs keep their persisted
	// next_run_at, so a restart does not re-fetch sources that are still fresh.
	w, err := worker.NewWorker(dbInstance, cfg)
	if err != nil {
		log.Fatalf("Failed to initialize worker: %v", err)
	}
	if err := w.Start(ctx); err != nil {
		log.Fatalf("Failed to start worker: %v", err)
	}
	defer w.Stop()

	log.Println("Server ready. Refreshes run in the background; press r in the TUI to refresh.")

	// Run TUI (blocking call)
	tuiApp := tui.NewTUI(srv, w)
	if err := tuiApp.Run(); err != nil {
		log.Fatalf("TUI error: %v", err)
	}

	log.Println("Shutdown complete.")
}
