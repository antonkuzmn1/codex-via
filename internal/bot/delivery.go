package bot

import (
	"context"
	"errors"
	"log"
	"time"
)

var (
	ErrInlineExpired = errors.New("inline query expired")
	ErrCannotMessage = errors.New("cannot message user")
)

const (
	inlineRequestTimeout = time.Second
	messageLimit         = 4096
)

type InlineResult struct {
	ID   string
	Text string
}

type Delivery interface {
	Answer(ctx context.Context, id string, results []InlineResult, start bool) error
	Send(ctx context.Context, userID int64, message, shareQuery string) error
}

func (b *Service) answer(ctx context.Context, id, result string, start bool) error {
	var results []InlineResult
	if result != "" {
		results = []InlineResult{{ID: "reply", Text: result}}
	}
	return b.answerResults(ctx, id, results, start)
}

func (b *Service) answerResults(ctx context.Context, id string, results []InlineResult, start bool) error {
	requestCtx, cancel := context.WithTimeout(ctx, inlineRequestTimeout)
	defer cancel()

	err := b.delivery.Answer(requestCtx, id, results, start)
	if err != nil && errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		err = context.DeadlineExceeded
	}
	if err != nil && !errors.Is(err, ErrInlineExpired) && ctx.Err() == nil {
		log.Print("inline answer failed")
	}
	return err
}

func (b *Service) answerEmptyAsync(ctx context.Context, id string) {
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		b.answer(ctx, id, "", false)
	}()
}

func (b *Service) deliverFallback(ctx context.Context, key resultKey, current *job, oversized bool) {
	current.fallback.Do(func() {
		shareQuery := ""
		if !current.failed && !oversized {
			if b.cacheResult(key, current, current.result, true) && current.replyID != "" {
				shareQuery = sharePrefix + current.replyID
			}
		}
		if b.sendPrivate(ctx, key.userID, current.result, shareQuery) {
			log.Print("Reply sent to the user's private chat")
			if oversized && !current.failed {
				b.cacheResult(key, current, privateCopy, true)
			}
		}
	})
}

func (b *Service) sendPrivate(ctx context.Context, userID int64, message, shareQuery string) bool {
	for _, part := range splitMessage(message) {
		if err := b.delivery.Send(ctx, userID, part, shareQuery); err != nil {
			if errors.Is(err, ErrCannotMessage) {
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
