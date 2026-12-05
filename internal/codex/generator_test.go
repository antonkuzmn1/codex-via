package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"codex-via/internal/bot"
)

func fakeCodex(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCodexInvocation(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("TELEGRAM_BOT_TOKEN", "test-bot-token")
	t.Setenv("MAKEFLAGS", "-- TELEGRAM_BOT_TOKEN=test-bot-token")
	t.Setenv("TEST_CODEX_MARKER", "present")
	t.Setenv("TEST_CODEX_WORKDIR", workDir)
	path := fakeCodex(t, `
test -z "${TELEGRAM_BOT_TOKEN+x}"
test -z "${MAKEFLAGS+x}"
test "$TEST_CODEX_MARKER" = present
test "$PWD" = "$TEST_CODEX_WORKDIR"
test "$1 $2 $3" = "exec --sandbox read-only"
test "$4" = "-c"
test "$5" = 'approval_policy="never"'
test "$6 $7 $8 $9" = "--ephemeral --ignore-user-config --skip-git-repo-check --output-last-message"
test "${11}" = "-"
test "$(cat)" = "private prompt"
printf 'unrelated progress\n'
printf 'final reply\n' > "${10}"
`)
	result, err := New(path, workDir)(context.Background(), "private prompt")
	if err != nil || result != "final reply\n" {
		t.Fatalf("got reply %q and error %v", result, err)
	}
}

func TestCodexFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		script string
		want   error
	}{
		{"missing executable", "", bot.ErrGenerationStart},
		{"nonzero exit", "printf 'private prompt' >&2; exit 1", bot.ErrGenerationExit},
		{"missing output", "exit 0", bot.ErrGenerationEmpty},
		{"blank output", `printf '  \n' > "${10}"`, bot.ErrGenerationEmpty},
	} {
		t.Run(test.name, func(t *testing.T) {
			workDir := t.TempDir()
			path := filepath.Join(workDir, "missing")
			if test.script != "" {
				path = fakeCodex(t, test.script)
			}
			result, err := New(path, workDir)(context.Background(), "private prompt")
			if !errors.Is(err, test.want) || result != "" {
				t.Fatalf("got reply %q and error %v, want %v", result, err, test.want)
			}
		})
	}
}

func TestCodexProcessStopsWhenCanceled(t *testing.T) {
	workDir := t.TempDir()
	path := fakeCodex(t, "touch started; sleep 60 & wait")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exited := make(chan error, 1)
	go func() {
		_, err := New(path, workDir)(ctx, "prompt")
		exited <- err
	}()

	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(workDir, "started")); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("Codex did not start")
		case <-ticker.C:
		}
	}

	cancel()
	select {
	case err := <-exited:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context cancellation", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Codex did not exit after cancellation")
	}
}
