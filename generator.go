package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type generator func(context.Context, string) (string, error)

var (
	errGenerationTimeout = errors.New("generation timed out")
	errGenerationStart   = errors.New("could not start Codex")
	errGenerationExit    = errors.New("Codex exited unsuccessfully")
	errGenerationEmpty   = errors.New("Codex returned no reply")
)

func generationErrorText(err error) string {
	switch {
	case errors.Is(err, errGenerationTimeout):
		return "Generation timed out. Try again."
	case errors.Is(err, errGenerationStart):
		return "Could not start Codex. Try again."
	case errors.Is(err, errGenerationEmpty):
		return "Codex returned no reply. Try again."
	default:
		return "Generation failed. Try again."
	}
}

func stubGenerator(delay time.Duration) generator {
	return func(ctx context.Context, prompt string) (string, error) {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
			return "Stub reply: " + prompt, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

func codexGenerator(executable, workDir string) generator {
	return func(ctx context.Context, prompt string) (string, error) {
		outputDir, err := os.MkdirTemp("", "codex-via-")
		if err != nil {
			return "", errGenerationStart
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
			return "", errGenerationStart
		}
		err = cmd.Wait()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", errGenerationExit
		}
		output, err := os.ReadFile(outputPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errGenerationExit
		}
		if len(strings.TrimSpace(string(output))) == 0 {
			return "", errGenerationEmpty
		}
		return string(output), nil
	}
}
