package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"codex-via/internal/bot"
	"codex-via/internal/codex"
	"codex-via/internal/telegram"
)

func main() {
	path := flag.String("config", "config.json", "Path to the local JSON configuration")
	flag.Parse()

	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required")
	}
	cfg, err := loadConfig(*path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	api := telegram.New(token, &http.Client{Timeout: 45 * time.Second})
	generate := bot.Stub(cfg.delay)
	if cfg.Generator == "codex" {
		workDir := cfg.CodexWorkDir
		if workDir == "" {
			workDir, err = os.MkdirTemp("", "codex-via-work-")
			if err != nil {
				log.Fatal("cannot create temporary Codex working directory")
			}
			defer os.RemoveAll(workDir)
		} else if err := os.MkdirAll(workDir, 0o700); err != nil {
			log.Fatal("cannot create Codex working directory")
		}
		generate = codex.New(cfg.CodexExecutable, workDir)
	}
	service := bot.New(bot.Config{
		AllowedIDs:        cfg.AllowedIDs,
		InlineDeadline:    cfg.deadline,
		GenerationTimeout: cfg.timeout,
		SingleJob:         cfg.Generator == "codex",
	}, api, generate)

	log.Printf("Starting Telegram bot (%s generator, inline deadline %s, generation timeout %s, %d configured user IDs)",
		cfg.Generator, cfg.deadline, cfg.timeout, len(cfg.AllowedIDs))
	log.Print("Waiting for Telegram long polling")
	api.Poll(ctx, service.HandleInline, service.HandleStart)
	service.Wait()
	log.Print("Telegram bot stopped")
}
