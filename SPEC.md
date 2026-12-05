# codex-via implementation specification

## Goal

Build a lightweight Go service that uses an existing Codex CLI installation to generate Telegram inline replies. Run one instance on a Linux VM and support local development on macOS. Deliver a single Go binary with no database.

## User flow

1. An allowed user opens the bot's private chat and presses **Start** to enable private delivery.
2. In a private conversation or group, the user types `@botname Draft a reply!!`. The service trims surrounding whitespace, strips the trailing `!!`, and starts generation only if the remaining prompt is nonempty.
3. If the result is ready within the inline window, Telegram displays one selectable result. Selecting it posts the text under the user's name with the `via @botname` attribution.
4. If the inline window closes first, the bot returns an empty result list and sends the generated text to the user's private chat when ready. An explicit Telegram rejection because the inline query has expired also triggers private delivery.
5. The private copy of a reply that fits inline includes a **Send via bot** button. It opens a chat picker and fills in an inline query that retrieves that ready reply. Typing just `@botname` shows up to five recent replies for that user, newest first. Shared queries and recent results expire after five minutes and do not start generation.
6. The user can repeat the same prompt within five minutes after a slow result completes and select the cached answer inline without running Codex again.

Telegram's [InlineQuery](https://core.telegram.org/bots/api#inlinequery) carries the typed query. Include any quoted message in the prompt manually.

## Stage 1 — Prove the Telegram flow with a stub

- Use [long polling](https://core.telegram.org/bots/api#getupdates) with a positive timeout. Keep polling independently of request processing. Subscribe to inline queries and messages for private `/start`.
- Load allowed numeric Telegram user IDs from a local config. Check the sender before handling `/start`, reading results, or scheduling work. Return empty results for unlisted senders and invalid generation prompts. Ignore unrelated messages.
- Set `is_personal=true` and `cache_time=0` on inline answers. Use plain text for generated results and private messages.
- Implement a configurable inline deadline of five seconds initially, measured from receipt of the query. This is a service setting to validate with a test bot. The generation job must survive expiry of its inline deadline.
- Handle private delivery failures without logging prompt or answer text. If Telegram reports that the bot cannot message the user, give the allowed user a **Start** link on a subsequent inline call. Split oversized results for private delivery using Telegram's message limits and preserve their complete text. If an oversized result is requested again, direct the user to the private copy.
- Validate a fast stub and a delayed stub in both a private conversation with another person and a group. Verify `via` attribution, one private delivery for the delayed result, and zero generation calls from an unlisted test account.

## Stage 2 — Integrate Codex and bound resource use

- Invoke `codex exec` directly, pass the prompt over stdin, and capture the final assistant text. Use a dedicated working directory and `read-only` sandbox. Run under the service account and keep the Telegram token out of the child process environment.
- Allow one active Codex job per service instance. While busy, a distinct valid prompt gets a retry-later status in the inline results. Coalesce pending requests by allowed user ID and normalized prompt. Deduplicate replayed Telegram updates and coordinate private delivery once per job within a running instance.
- Apply a configurable overall generation timeout of 120 seconds initially. Stop the process on timeout, release the job slot, and report a concise error through the available delivery channel. Handle process startup failure, nonzero exit, and empty output.
- Keep completed results that used private fallback in a bounded in-memory cache for five minutes, keyed by user ID and normalized prompt. A cache hit returns the result without sending another private message. In-flight work and cached results are lost on service restart.
- Cover timeout handling, duplicate updates, coalescing, concurrent distinct prompts, and user isolation with repeatable tests.

## Priority fixes before Stage 3

1. Give Telegram inline answers a short request timeout separate from the long-poll timeout. After the inline deadline, attempt the empty inline answer independently so a stalled request cannot delay delivery of a ready reply to the user's private chat. Add an automated test with a stalled inline request.
2. Decouple Telegram polling from the generation lifecycle. The poller dispatches updates through handlers and waits for its own handler calls. The bot service owns and waits for its generation workers. The entry point coordinates shutdown.
3. Give job lookup explicit outcomes for new or shared work, a cache hit, a busy slot, and private-chat onboarding. Check onboarding state once per inline request and choose user-facing text in the bot service.
4. Once these boundaries are in place, keep startup and shutdown in root `main.go` and move configuration loading and validation to root `config.go`. Put orchestration, jobs, cache, and delivery policy in `internal/bot`, Telegram API and polling in `internal/telegram`, and subprocess execution in `internal/codex`. Keep tests with the components they exercise. Preserve `go run .` and `make run`, then run race-enabled tests and a Linux build.

## Stage 3 — Package for the Linux VM

- Provide a build target for Linux amd64 and arm64. Document how to choose the matching binary and Codex CLI on the VM.
- Deliver an example config with allowed IDs, executable path, working directory, and both deadlines. Read the bot token from an environment variable. Keep the token, prompts, and generated text out of service logs.
- Provide a README covering inline activation through BotFather, private chat onboarding, local macOS testing, and Linux setup. Include a systemd unit template for a dedicated service account and document how to check the CLI installation and authentication under that account.
- Use automated checks to verify that polling remains responsive during long generation, a timeout frees the job slot, and the service handles requests after a restart.
- Deliver the Go source, tests, sample config, README, and systemd template. Record the checks run.

## Implementation ownership

Assign all three stages to one implementation agent. Finish the Telegram stub checks before introducing Codex. Keep the update receiver and the generation and delivery logic independent so a future transport change can reuse the same behavior.
