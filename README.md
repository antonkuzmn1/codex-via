# codex-via

A lightweight Go service designed to generate Telegram inline replies using the Codex CLI.

> The entire app is written by AI agents. There's no point digging through the slop code, and editing it by hand is strictly for sadomasochists.

## Test the Telegram stub

Create a test bot with BotFather and enable inline mode using `/setinline`. Copy `config.example.json` to `config.json`, then replace the sample ID with the numeric Telegram IDs of your allowed test accounts. Set `TELEGRAM_BOT_TOKEN` in your local environment.

```sh
go run . -config config.json
```

Open the bot's private chat and press **Start**. In a private chat with another person and in a group, type `@your_bot Draft a reply!!` and select **Use this reply**. Check that the posted text reads `Stub reply: Draft a reply` and Telegram displays `via @your_bot`.

Stop the process, set `stub_delay` to `8s`, and restart it. Repeat the test in both chats. With the default five-second inline deadline, each request should produce an empty inline result list and one reply in your private chat with the bot. Repeat with an unlisted test account and verify that it cannot use the inline results or receive private replies. The automated test checks that unlisted senders cause zero generation calls.

Run the automated checks with `go test -race ./...`.
