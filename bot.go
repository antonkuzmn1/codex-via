package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"log"
	"strings"
	"sync"
	"time"
)

var (
	errInlineExpired = errors.New("inline query expired")
	errCannotMessage = errors.New("cannot message user")
)

const messageLimit = 4096

type delivery interface {
	answer(ctx context.Context, id, result string, start bool) error
	send(ctx context.Context, userID int64, message string) error
}

type resultKey struct {
	userID int64
	prompt [32]byte
}

type bot struct {
	delivery          delivery
	allowed           map[int64]bool
	deadline          time.Duration
	generationTimeout time.Duration
	generate          generator
	singleJob         bool

	mu         sync.Mutex
	needsStart map[int64]bool
	jobs       map[resultKey]*job
	results    map[resultKey]cachedResult
	generating bool
	workers    sync.WaitGroup
}

func (b *bot) start(ctx context.Context, userID int64) {
	if !b.allowed[userID] {
		return
	}
	if b.sendPrivate(ctx, userID, "Ready. End your inline prompt with !! to generate a reply.") {
		log.Print("Private chat onboarding acknowledged")
	}
}

func (b *bot) inline(ctx context.Context, id string, userID int64, query string, received time.Time) {
	if !b.allowed[userID] {
		b.answer(ctx, id, "", false)
		return
	}
	query = strings.TrimSpace(query)
	prompt := strings.TrimSpace(strings.TrimSuffix(query, "!!"))
	key := resultKey{userID, sha256.Sum256([]byte(prompt))}

	b.mu.Lock()
	start := b.needsStart[userID]
	b.mu.Unlock()
	if start || !strings.HasSuffix(query, "!!") || prompt == "" {
		b.answer(ctx, id, "", start)
		return
	}

	current, status := b.findJob(ctx, key, prompt)
	if current == nil {
		b.answer(ctx, id, status, status == "")
		return
	}
	defer b.leaveJob(key, current)

	expires := received.Add(b.deadline)
	timer := time.NewTimer(time.Until(expires))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		b.answer(ctx, id, "", false)
	case <-current.done:
		if ctx.Err() != nil {
			return
		}
		if time.Now().Before(expires) && len(splitMessage(current.result)) == 1 {
			err := b.answer(ctx, id, current.result, false)
			if err == nil {
				log.Print("Inline reply accepted by Telegram")
			}
			if !errors.Is(err, errInlineExpired) {
				return
			}
		} else {
			b.answer(ctx, id, "", false)
		}
	}

	select {
	case <-ctx.Done():
	case <-current.done:
		b.deliverFallback(ctx, key, current, len(splitMessage(current.result)) > 1)
	}
}

func (b *bot) answer(ctx context.Context, id, result string, start bool) error {
	err := b.delivery.answer(ctx, id, result, start)
	if err != nil && !errors.Is(err, errInlineExpired) && ctx.Err() == nil {
		log.Print("inline answer failed")
	}
	return err
}

func (b *bot) sendPrivate(ctx context.Context, userID int64, message string) bool {
	for _, part := range splitMessage(message) {
		if err := b.delivery.send(ctx, userID, part); err != nil {
			if errors.Is(err, errCannotMessage) {
				b.mu.Lock()
				b.needsStart[userID] = true
				b.mu.Unlock()
			}
			if ctx.Err() == nil {
				log.Print("private delivery failed")
			}
			return false
		}
	}
	b.mu.Lock()
	delete(b.needsStart, userID)
	b.mu.Unlock()
	return true
}

// Count UTF-16 units conservatively and split only at rune boundaries.
func splitMessage(message string) []string {
	var parts []string
	start, length := 0, 0
	for index, char := range message {
		size := 1
		if char > 0xffff {
			size = 2
		}
		if length+size > messageLimit {
			parts = append(parts, message[start:index])
			start, length = index, 0
		}
		length += size
	}
	return append(parts, message[start:])
}
