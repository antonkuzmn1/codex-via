package bot

import (
	"context"
	"time"
)

func Stub(delay time.Duration) func(context.Context, string) (string, error) {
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
