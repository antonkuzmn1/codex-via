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
