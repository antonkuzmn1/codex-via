GO ?= go
CONFIG ?= config.json
BINARY ?= bin/codex-via

.PHONY: help setup run build test vet check

help:
	@printf '%s\n' \
		'make setup  Create config.json from the example if needed' \
		'make run    Run the bot with TELEGRAM_BOT_TOKEN from the environment' \
		'make build  Build bin/codex-via' \
		'make test   Run Go tests with the race detector' \
		'make vet    Run go vet' \
		'make check  Run tests and go vet'

setup:
	@if [ -e "$(CONFIG)" ]; then \
		printf 'Using existing %s\n' "$(CONFIG)"; \
	else \
		cp -n config.example.json "$(CONFIG)" && \
		printf 'Edit allowed_user_ids in %s before running the bot.\n' "$(CONFIG)"; \
	fi

run:
	@if [ -z "$$TELEGRAM_BOT_TOKEN" ]; then \
		printf '%s\n' 'Export TELEGRAM_BOT_TOKEN in your shell before running the bot.' >&2; \
		exit 1; \
	fi
	@if [ ! -f "$(CONFIG)" ]; then \
		printf '%s\n' 'Config file is missing. Run make setup and edit allowed_user_ids.' >&2; \
		exit 1; \
	fi
	$(GO) run . -config "$(CONFIG)"

build:
	@mkdir -p "$(dir $(BINARY))"
	$(GO) build -o "$(BINARY)" .

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

check: test vet
