package bot

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"strings"
	"sync"
	"time"
)

type Config struct {
	AllowedIDs        []int64
	InlineDeadline    time.Duration
	GenerationTimeout time.Duration
	SingleJob         bool
}

type resultKey struct {
	userID int64
	prompt [32]byte
}

type Service struct {
	delivery          Delivery
	allowed           map[int64]bool
	deadline          time.Duration
	generationTimeout time.Duration
	generate          func(context.Context, string) (string, error)
	singleJob         bool

	mu         sync.Mutex
	needsStart map[int64]bool
	jobs       map[resultKey]*job
	results    map[resultKey]cachedResult
	generating bool
	workers    sync.WaitGroup
}

func New(cfg Config, delivery Delivery, generate func(context.Context, string) (string, error)) *Service {
	allowed := make(map[int64]bool, len(cfg.AllowedIDs))
	for _, id := range cfg.AllowedIDs {
		allowed[id] = true
	}
	return &Service{
		delivery: delivery, allowed: allowed, deadline: cfg.InlineDeadline,
		generationTimeout: cfg.GenerationTimeout, generate: generate, singleJob: cfg.SingleJob,
		needsStart: make(map[int64]bool), jobs: make(map[resultKey]*job),
		results: make(map[resultKey]cachedResult),
	}
}

// Wait waits for background work after the caller has stopped dispatching updates.
func (b *Service) Wait() {
	b.workers.Wait()
}

func (b *Service) HandleStart(ctx context.Context, userID int64) {
	if !b.allowed[userID] {
		return
	}
	if b.sendPrivate(ctx, userID, "Ready. End your inline prompt with !! to generate a reply.", "") {
		log.Print("Private chat onboarding acknowledged")
	}
}

func (b *Service) HandleInline(ctx context.Context, id string, userID int64, query string, received time.Time) {
	if !b.allowed[userID] {
		b.answer(ctx, id, "", false)
		return
	}
	query = strings.TrimSpace(query)
	if shareID, share := strings.CutPrefix(query, sharePrefix); query == "" || share && !strings.HasSuffix(query, "!!") {
		results, start := b.savedReplies(userID, shareID, share)
		b.answerResults(ctx, id, results, start)
		return
	}
	prompt, complete := strings.CutSuffix(query, "!!")
	prompt = strings.TrimSpace(prompt)
	if !complete {
		prompt = ""
	}
	key := resultKey{userID, sha256.Sum256([]byte(prompt))}

	lookup := b.findJob(ctx, key, prompt)
	switch lookup.status {
	case needsOnboarding:
		b.answer(ctx, id, "", true)
		return
	case invalidPrompt:
		b.answer(ctx, id, "", false)
		return
	case cachedReply:
		b.answer(ctx, id, lookup.reply, false)
		return
	case busy:
		b.answer(ctx, id, retryLater, false)
		return
	}
	current := lookup.job
	defer b.leaveJob(key, current)

	expires := received.Add(b.deadline)
	timer := time.NewTimer(time.Until(expires))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		b.answerEmptyAsync(ctx, id)
	case <-current.done:
		if ctx.Err() != nil {
			return
		}
		if time.Now().Before(expires) && len(splitMessage(current.result)) == 1 {
			inlineCtx, cancel := context.WithDeadline(ctx, expires)
			err := b.answer(inlineCtx, id, current.result, false)
			cancel()
			if err == nil {
				log.Print("Inline reply accepted by Telegram")
				if !current.failed {
					b.cacheResult(key, current, current.result, false)
				}
			}
			if !errors.Is(err, ErrInlineExpired) && !errors.Is(err, context.DeadlineExceeded) {
				return
			}
		} else {
			b.answerEmptyAsync(ctx, id)
		}
	}

	select {
	case <-ctx.Done():
	case <-current.done:
		if ctx.Err() == nil {
			b.deliverFallback(ctx, key, current, len(splitMessage(current.result)) > 1)
		}
	}
}
