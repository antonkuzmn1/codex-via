GO ?= go
CONFIG ?= config.json
BINARY ?= bin/codex-via
TOKEN_FILE := .local/telegram-token

.PHONY: help setup run build build-linux test vet check

help:
	@printf '%s\n' \
		'make setup  Create the local config and prompt for the bot token' \
		'make run    Run the bot with the saved or exported token' \
		'make build  Build bin/codex-via' \
		'make build-linux  Build Linux amd64 and arm64 binaries' \
		'make test   Run Go tests with the race detector' \
		'make vet    Run go vet' \
		'make check  Run tests and go vet'

setup: SHELL := /bin/bash
setup:
	@if [ -e "$(CONFIG)" ]; then \
		printf 'Using existing %s\n' "$(CONFIG)"; \
	else \
		cp -n config.example.json "$(CONFIG)" && \
		printf 'Edit allowed_user_ids in %s before running the bot.\n' "$(CONFIG)"; \
	fi
	@if [ -s "$(TOKEN_FILE)" ]; then \
		printf '%s\n' 'Using the saved Telegram bot token.'; \
	else \
		IFS= read -rsp 'Telegram bot token: ' token; status=$$?; printf '\n'; \
		if [ "$$status" -ne 0 ] || [ -z "$$token" ]; then \
			printf '%s\n' 'A Telegram bot token is required.' >&2; exit 1; \
		fi; \
		umask 077; \
		mkdir -p "$(dir $(TOKEN_FILE))" || exit 1; \
		if [ -e "$(TOKEN_FILE)" ]; then chmod 600 "$(TOKEN_FILE)" || exit 1; fi; \
		printf '%s\n' "$$token" > "$(TOKEN_FILE)"; \
	fi

run:
	@if [ ! -f "$(CONFIG)" ]; then \
		printf '%s\n' 'Config file is missing. Run make setup and edit allowed_user_ids.' >&2; \
		exit 1; \
	fi
	@if [ -z "$$TELEGRAM_BOT_TOKEN" ] && [ -r "$(TOKEN_FILE)" ]; then \
		IFS= read -r TELEGRAM_BOT_TOKEN < "$(TOKEN_FILE)"; \
	fi; \
	if [ -z "$$TELEGRAM_BOT_TOKEN" ]; then \
		printf '%s\n' 'Telegram bot token is missing. Run make setup.' >&2; exit 1; \
	fi; \
	export TELEGRAM_BOT_TOKEN; \
	exec $(GO) run . -config "$(CONFIG)"

build:
	@mkdir -p "$(dir $(BINARY))"
	$(GO) build -o "$(BINARY)" .

build-linux:
	@mkdir -p "$(dir $(BINARY))"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -o "$(BINARY)-linux-amd64" .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -o "$(BINARY)-linux-arm64" .

test:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

check: test vet
