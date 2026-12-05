# codex-via

A lightweight Go service designed to generate Telegram inline replies using the Codex CLI.

> The entire app is written by AI agents. There's no point digging through the slop code, and editing it by hand is strictly for sadomasochists.

## Test the Telegram stub

You need Go 1.22 or later, Make, Bash, and a Telegram test bot. Create the bot with BotFather using `/newbot`, then enable inline mode using `/setinline`.

```sh
make setup
```

Paste the token from BotFather when prompted. Setup hides your input and saves the token in `.local/telegram-token` with owner-only permissions. Git ignores this file. To replace the saved token, delete that file and run `make setup` again.

Open `config.json` and replace the sample ID in `allowed_user_ids` with your numeric Telegram user ID. Keep `stub_delay` at `0s` for the first run.

```sh
make run
```

Make passes the saved token to the bot as `TELEGRAM_BOT_TOKEN`. An exported `TELEGRAM_BOT_TOKEN` takes precedence.

The bot writes startup, polling, and delivery logs to the terminal. The confirmation that long polling is active appears after the first successful Telegram response, which can take up to 30 seconds if there are no updates.

Open the bot's private chat and press **Start**. In a private chat with another person and in a group, type `@your_bot Draft a reply!!` and select **Use this reply**. Check that the posted text reads `Stub reply: Draft a reply` and Telegram displays `via @your_bot`.

Press Ctrl+C, set `stub_delay` to `8s` in `config.json`, and run `make run` again. Repeat the test in both chats. With the default five-second inline deadline, each request should produce an empty inline result list and one reply in your private chat with the bot. Repeat with an unlisted test account and verify that it cannot use the inline results or receive private replies. The automated test checks that unlisted senders cause zero generation calls.

Run `make check` for race-enabled tests and `go vet`. Run `make build` to produce `bin/codex-via`. By default, `make` lists the available targets.

## Enable Codex generation

Install the Codex CLI and run `codex login status` as the account that will run the bot. Set `"generator": "codex"` in `config.json` and restart the bot. Configurations that omit `generator` use the stub.

- `codex_executable` defaults to `codex` on PATH. You can set an absolute path to select a specific installation.
- `codex_work_dir` can point to a dedicated empty directory accessible to the service account. If it is empty or omitted, the bot creates a temporary working directory for this service instance.
- `generation_timeout` defaults to `120s`. `inline_deadline` defaults to `5s`.
- Codex runs in the read-only sandbox with approvals disabled, ephemeral sessions, and no user configuration. Authentication still uses the service account's Codex credentials.

Only one Codex job runs at a time. Repeating the same prompt while it is running joins the job, and a different prompt gets a retry status. When a job falls back to private delivery, the same user can submit it again within five minutes of generation completing to see its cached result inline. Oversized replies stay in the private chat.

### Measure on the Linux VM

Send representative short and long inline prompts from the test account. Record generation latency from the bot's `Generation completed in` lines. Read `VmHWM` in `/proc/<bot-pid>/status` after the run for the Go service's peak resident memory. To capture elapsed time and peak resident memory for each Codex invocation, temporarily point `codex_executable` at a private wrapper like this one. Use paths owned by the service account and restore the usual executable path after the run.

```sh
#!/bin/sh
exec /usr/bin/time -f 'elapsed=%e peak_rss_kib=%M' -a -o /path/to/private/codex-time.log /path/to/codex "$@"
```
