package codex

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"codex-via/internal/bot"
)

// New returns a generator backed by a Codex subprocess.
func New(executable, workDir string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, prompt string) (string, error) {
		outputDir, err := os.MkdirTemp("", "codex-via-")
		if err != nil {
			return "", bot.ErrGenerationStart
		}
		defer os.RemoveAll(outputDir)

		outputPath := filepath.Join(outputDir, "reply")
		cmd := exec.CommandContext(ctx, executable, "exec", "--sandbox", "read-only",
			"-c", `approval_policy="never"`, "--ephemeral", "--ignore-user-config", "--skip-git-repo-check",
			"--output-last-message", outputPath, "-")
		cmd.Dir = workDir
		cmd.Stdin = strings.NewReader(prompt)
		inherited := cmd.Environ()
		cmd.Env = make([]string, 0, len(inherited))
		token := os.Getenv("TELEGRAM_BOT_TOKEN")
		for _, variable := range inherited {
			// A make command-line assignment can also appear in MAKEFLAGS.
			if strings.HasPrefix(variable, "TELEGRAM_BOT_TOKEN=") ||
				token != "" && strings.Contains(variable, token) {
				continue
			}
			cmd.Env = append(cmd.Env, variable)
		}

		// Kill the process group so a command launched by Codex cannot keep running
		// after the generation deadline or service shutdown.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		cmd.WaitDelay = time.Second

		if err := cmd.Start(); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", bot.ErrGenerationStart
		}
		err = cmd.Wait()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", bot.ErrGenerationExit
		}
		output, err := os.ReadFile(outputPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", bot.ErrGenerationExit
		}
		if len(strings.TrimSpace(string(output))) == 0 {
			return "", bot.ErrGenerationEmpty
		}
		return string(output), nil
	}
}
