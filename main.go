package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type config struct {
	AllowedIDs     []int64 `json:"allowed_user_ids"`
	InlineDeadline string  `json:"inline_deadline"`
	StubDelay      string  `json:"stub_delay"`
}

func main() {
	path := flag.String("config", "config.json", "Path to the local JSON configuration")
	flag.Parse()

	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required")
	}
	cfg, deadline, delay, err := loadConfig(*path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	api := &telegram{
		endpoint: "https://api.telegram.org/bot" + token + "/",
		client:   &http.Client{Timeout: 45 * time.Second},
	}
	service := &bot{
		delivery: api,
		allowed:  make(map[int64]bool, len(cfg.AllowedIDs)),
		deadline: deadline,
		generate: func(ctx context.Context, prompt string) string {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
				return "Stub reply: " + prompt
			case <-ctx.Done():
				return ""
			}
		},
		needsStart: make(map[int64]bool),
		oversized:  make(map[resultKey]time.Time),
	}
	for _, id := range cfg.AllowedIDs {
		service.allowed[id] = true
	}

	log.Printf("Starting Telegram bot (stub delay %s, inline deadline %s, %d allowed users)", delay, deadline, len(service.allowed))
	log.Print("Waiting for Telegram long polling")
	api.poll(ctx, service)
	log.Print("Telegram bot stopped")
}

func loadConfig(path string) (config, time.Duration, time.Duration, error) {
	var cfg config
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, 0, 0, errors.New("cannot read config file")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, 0, 0, errors.New("invalid config JSON")
	}
	if len(cfg.AllowedIDs) == 0 {
		return cfg, 0, 0, errors.New("allowed_user_ids must contain a Telegram user ID")
	}
	for _, id := range cfg.AllowedIDs {
		if id <= 0 {
			return cfg, 0, 0, errors.New("allowed_user_ids must be positive integers")
		}
	}
	deadline, delay := 5*time.Second, time.Duration(0)
	if cfg.InlineDeadline != "" {
		deadline, err = time.ParseDuration(cfg.InlineDeadline)
		if err != nil || deadline <= 0 {
			return cfg, 0, 0, errors.New("inline_deadline must be a positive duration")
		}
	}
	if cfg.StubDelay != "" {
		delay, err = time.ParseDuration(cfg.StubDelay)
		if err != nil || delay < 0 {
			return cfg, 0, 0, errors.New("stub_delay must be a nonnegative duration")
		}
	}
	return cfg, deadline, delay, nil
}
