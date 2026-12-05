package main

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	resultTTL        = 5 * time.Minute
	maxCachedResults = 128
	retryLater       = "Codex is busy. Try again shortly."
	privateCopy      = "See the full reply in your private chat with this bot."
)

type job struct {
	done       chan struct{}
	result     string
	failed     bool
	finishedAt time.Time
	clients    int
	fallback   sync.Once
}

type cachedResult struct {
	text    string
	expires time.Time
}

// findJob returns a cached reply, joins a live job, or reserves the generation slot.
func (b *bot) findJob(ctx context.Context, key resultKey, prompt string) (*job, string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.needsStart[key.userID] {
		return nil, ""
	}
	if cached, ok := b.results[key]; ok {
		if time.Now().Before(cached.expires) {
			return nil, cached.text
		}
		delete(b.results, key)
	}
	if existing := b.jobs[key]; existing != nil {
		existing.clients++
		return existing, ""
	}
	if b.singleJob && b.generating {
		return nil, retryLater
	}

	current := &job{done: make(chan struct{}), clients: 1}
	if b.jobs == nil {
		b.jobs = make(map[resultKey]*job)
	}
	b.jobs[key] = current
	b.generating = true
	b.workers.Add(1)
	go b.runJob(ctx, current, prompt)
	return current, ""
}

func (b *bot) runJob(ctx context.Context, current *job, prompt string) {
	defer b.workers.Done()
	if b.generationTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, b.generationTimeout)
		defer cancel()
	}

	started := time.Now()
	log.Print("Generation started")
	result, err := b.generate(ctx, prompt)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = errGenerationTimeout
	}
	if err == nil && strings.TrimSpace(result) == "" {
		err = errGenerationEmpty
	}
	if err == nil {
		log.Printf("Generation completed in %s", time.Since(started).Round(time.Millisecond))
	} else if !errors.Is(err, context.Canceled) {
		log.Printf("Generation failed after %s. %s", time.Since(started).Round(time.Millisecond), generationErrorText(err))
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.generating = false
	current.finishedAt = time.Now()
	current.result, current.failed = result, err != nil
	if current.failed {
		current.result = generationErrorText(err)
	}
	close(current.done)
}

func (b *bot) leaveJob(key resultKey, current *job) {
	b.mu.Lock()
	defer b.mu.Unlock()
	current.clients--
	if current.clients == 0 {
		delete(b.jobs, key)
	}
}

func (b *bot) deliverFallback(ctx context.Context, key resultKey, current *job, oversized bool) {
	current.fallback.Do(func() {
		delivered := b.sendPrivate(ctx, key.userID, current.result)
		if delivered {
			log.Print("Reply sent to the user's private chat")
		}
		if current.failed || oversized && !delivered || ctx.Err() != nil {
			return
		}
		text := current.result
		if oversized {
			text = privateCopy
		}
		b.cacheResult(key, text, current.finishedAt.Add(resultTTL))
	})
}

func (b *bot) cacheResult(key resultKey, text string, expires time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if !now.Before(expires) {
		return
	}
	if b.results == nil {
		b.results = make(map[resultKey]cachedResult)
	}
	oldestKey, oldestTime := key, now.Add(resultTTL)
	for existing, entry := range b.results {
		if !now.Before(entry.expires) {
			delete(b.results, existing)
		} else if entry.expires.Before(oldestTime) {
			oldestKey, oldestTime = existing, entry.expires
		}
	}
	if len(b.results) >= maxCachedResults {
		delete(b.results, oldestKey)
	}
	b.results[key] = cachedResult{text, expires}
}
