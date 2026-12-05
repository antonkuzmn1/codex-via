# codex-via

A lightweight Go service designed to generate Telegram inline replies using the Codex CLI.

> The entire app is written by AI agents. There's no point digging through the slop code, and editing it by hand is strictly for sadomasochists.

## Telegram demo

Type a prompt after the bot's username and select **Use this reply** to send the generated message.

| Select the inline result | See the sent reply |
| --- | --- |
| ![Telegram showing the Use this reply option above the compose box](docs/images/telegram-inline-result.jpg) | ![Sent Telegram message displaying via @kurwa_gpt_bot](docs/images/telegram-sent-reply.png) |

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

Press Ctrl+C, set `inline_deadline` to `5s` and `stub_delay` to `8s` in `config.json`, and run `make run` again. Repeat the test in both chats. With the default five-second inline deadline, each request should produce an empty inline result list and one reply in your private chat with the bot. Repeat with an unlisted test account and verify that it cannot use the inline results or receive private replies. The automated test checks that unlisted senders cause zero generation calls.

Run `make check` for race-enabled tests and `go vet`. Run `make build` to produce `bin/codex-via`. By default, `make` lists the available targets.

## Enable Codex generation

Install the Codex CLI and run `codex login status` as the account that will run the bot. Set `"generator": "codex"` in `config.json` and restart the bot. Configurations that omit `generator` use the stub.

- `codex_executable` defaults to `codex` on PATH. You can set an absolute path to select a specific installation.
- `codex_work_dir` can point to a dedicated empty directory accessible to the service account. If it is empty or omitted, the bot creates a temporary working directory for this service instance.
- `generation_timeout` defaults to `120s`. `inline_deadline` defaults to `5s`.
- Codex runs in the read-only sandbox with approvals disabled, ephemeral sessions, and no user configuration. Authentication still uses the service account's Codex credentials.

Only one Codex job runs at a time. Repeating the same prompt while it is running joins the job, and a different prompt gets a retry status. When a job falls back to private delivery, the same user can submit it again within five minutes of generation completing to see its cached result inline. Oversized replies stay in the private chat.

To share a completed private reply, press **Send via bot**, pick a chat, and select the inline result. In a chat you already have open, type just `@your_bot` to see your five most recent replies that fit inline. Both options use saved replies for up to five minutes. Oversized replies stay in the private chat.

## Install on a Linux VM

Run `make build-linux` from macOS or Linux with Go 1.22 or later. On the VM, run `uname -m` to choose the binary. Use `bin/codex-via-linux-amd64` for `x86_64` and `bin/codex-via-linux-arm64` for `aarch64`. Copy the matching binary, `config.example.json`, and `deploy/codex-via.service` to the VM.

On the VM, create the dedicated service account and install the files from the directory where you copied them.

```sh
case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
    *) echo "Unsupported VM architecture"; exit 1 ;;
esac
sudo useradd --system --user-group --create-home --home-dir /var/lib/codex-via --shell /usr/sbin/nologin codex-via
sudo chmod 0700 /var/lib/codex-via
sudo install -d -o codex-via -g codex-via -m 0700 /var/lib/codex-via/work
sudo install -m 0755 "codex-via-linux-$arch" /usr/local/bin/codex-via
sudo install -d -o root -g codex-via -m 0750 /etc/codex-via
sudo install -o root -g codex-via -m 0640 config.example.json /etc/codex-via/config.json
sudo install -m 0644 codex-via.service /etc/systemd/system/codex-via.service
```

Install the Codex CLI for the VM's architecture. The examples below use `/usr/local/bin/codex`. Set `codex_executable` and update the auth commands if you install elsewhere. For standalone binaries, see the [Codex CLI installation instructions](https://github.com/openai/codex#installing-and-running-codex-cli).

On a headless VM, enable device code login in your ChatGPT settings or have your workspace admin enable it. Run the following as the service account with its own home directory. Follow the link printed by the login command and complete the sign-in in your browser. The status command checks for credentials in the service account's environment. See the [Codex headless login guide](https://developers.openai.com/codex/auth#login-on-headless-devices) for other supported authentication methods.

```sh
sudo -u codex-via -H /usr/local/bin/codex --version
sudo -u codex-via -H /usr/local/bin/codex login --device-auth
sudo -u codex-via -H /usr/local/bin/codex login status
```

Edit `/etc/codex-via/config.json` with `sudoedit`. Set `allowed_user_ids` to the numeric IDs allowed to use the bot, `generator` to `"codex"`, `codex_executable` to `"/usr/local/bin/codex"`, and `codex_work_dir` to `"/var/lib/codex-via/work"`. The example sets a five-second inline deadline and a 120-second generation timeout.

Create a root-only environment file before editing it. In the editor, add a line in the form `TELEGRAM_BOT_TOKEN=value`, replacing `value` with the BotFather token.

```sh
sudo touch /etc/codex-via/telegram.env
sudo chmod 0600 /etc/codex-via/telegram.env
sudoedit /etc/codex-via/telegram.env
```

Activate inline mode using `/setinline` in BotFather. Stop any local instance using the same bot token before starting the service so the VM is the sole poller. Verify the unit, enable it at boot, and inspect its journal for the long-polling startup message.

```sh
sudo systemd-analyze verify /etc/systemd/system/codex-via.service
sudo systemctl daemon-reload
sudo systemctl enable --now codex-via.service
sudo systemctl status codex-via.service
sudo journalctl -u codex-via.service -n 50
```

Open the bot's private chat, press **Start**, and try an inline prompt ending in `!!`. After changing the config or rotating the token, run `sudo systemctl restart codex-via.service`. A restart discards pending generations and cached replies.

## Stage 3 verification

- `make check` passed on macOS, including race-enabled tests for polling during active generation, releasing the job slot on timeout, and handling an inline query after restarting the poller and bot service.
- `go test -race -run '^TestTelegramPollingAfterRestart$' -count=25 ./internal/telegram` passed using a fake Telegram transport.
- `make build-linux` passed for both architectures. `file` identified the outputs as statically linked Linux ELF executables for x86-64 and AArch64.

- Deployment on Linux amd64 was confirmed using a systemd user unit. Telegram long polling, a fast inline reply, private delivery after the inline deadline, and sending the completed reply through **Send via bot** all worked with real Codex.
- Linux arm64 was verified by cross-compilation. The system-wide unit template was reviewed against the install instructions.
