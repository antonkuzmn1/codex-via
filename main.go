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
	AllowedIDs        []int64 `json:"allowed_user_ids"`
	Generator         string  `json:"generator"`
	InlineDeadline    string  `json:"inline_deadline"`
	GenerationTimeout string  `json:"generation_timeout"`
	StubDelay         string  `json:"stub_delay"`
	CodexExecutable   string  `json:"codex_executable"`
	CodexWorkDir      string  `json:"codex_work_dir"`

	deadline time.Duration
	timeout  time.Duration
	delay    time.Duration
}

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

	api := &telegram{
		endpoint: "https://api.telegram.org/bot" + token + "/",
		client:   &http.Client{Timeout: 45 * time.Second},
	}
	generate := stubGenerator(cfg.delay)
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
		generate = codexGenerator(cfg.CodexExecutable, workDir)
	}
	service := &bot{
		delivery:          api,
		allowed:           make(map[int64]bool, len(cfg.AllowedIDs)),
		deadline:          cfg.deadline,
		generationTimeout: cfg.timeout,
		generate:          generate,
		singleJob:         cfg.Generator == "codex",
		needsStart:        make(map[int64]bool),
	}
	for _, id := range cfg.AllowedIDs {
		service.allowed[id] = true
	}

	log.Printf("Starting Telegram bot (%s generator, inline deadline %s, generation timeout %s, %d allowed users)",
		cfg.Generator, cfg.deadline, cfg.timeout, len(service.allowed))
	log.Print("Waiting for Telegram long polling")
	api.poll(ctx, service)
	log.Print("Telegram bot stopped")
}

func loadConfig(path string) (config, error) {
	cfg := config{
		Generator: "stub", CodexExecutable: "codex",
		deadline: 5 * time.Second, timeout: 120 * time.Second,
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, errors.New("cannot read config file")
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, errors.New("invalid config JSON")
	}
	if len(cfg.AllowedIDs) == 0 {
		return cfg, errors.New("allowed_user_ids must contain a Telegram user ID")
	}
	for _, id := range cfg.AllowedIDs {
		if id <= 0 {
			return cfg, errors.New("allowed_user_ids must be positive integers")
		}
	}
	if cfg.Generator != "codex" && cfg.Generator != "stub" {
		return cfg, errors.New("generator must be codex or stub")
	}
	if cfg.Generator == "codex" && cfg.CodexExecutable == "" {
		return cfg, errors.New("codex_executable must not be empty")
	}
	if cfg.InlineDeadline != "" {
		cfg.deadline, err = time.ParseDuration(cfg.InlineDeadline)
		if err != nil || cfg.deadline <= 0 {
			return cfg, errors.New("inline_deadline must be a positive duration")
		}
	}
	if cfg.StubDelay != "" {
		cfg.delay, err = time.ParseDuration(cfg.StubDelay)
		if err != nil || cfg.delay < 0 {
			return cfg, errors.New("stub_delay must be a nonnegative duration")
		}
	}
	if cfg.GenerationTimeout != "" {
		cfg.timeout, err = time.ParseDuration(cfg.GenerationTimeout)
		if err != nil || cfg.timeout <= 0 {
			return cfg, errors.New("generation_timeout must be a positive duration")
		}
	}
	return cfg, nil
}
