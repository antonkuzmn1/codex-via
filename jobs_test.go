package main

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testEvents struct {
	mu      sync.Mutex
	answers map[string]string
	buttons map[string]bool
	sent    map[int64][]string
}

func (d *testEvents) answer(_ context.Context, id, result string, start bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.answers[id] = result
	d.buttons[id] = start
	return nil
}

func (d *testEvents) send(_ context.Context, userID int64, message string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent[userID] = append(d.sent[userID], message)
	return nil
}

func (d *testEvents) answerFor(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.answers[id]
}

func newJobTestBot(generate generator) (*bot, *testEvents) {
	events := &testEvents{
		answers: map[string]string{}, buttons: map[string]bool{}, sent: map[int64][]string{},
	}
	return &bot{
		delivery: events, allowed: map[int64]bool{1: true, 2: true},
		deadline: time.Second, generationTimeout: 5 * time.Second, singleJob: true,
		generate: generate, needsStart: map[int64]bool{},
	}, events
}

func TestSingleJobCoalescesAndCachesPrivateFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	b, events := newJobTestBot(func(ctx context.Context, prompt string) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "reply " + prompt, nil
	})

	var requests sync.WaitGroup
	runSlow := func(id, query string) {
		requests.Add(1)
		go func() {
			defer requests.Done()
			b.inline(ctx, id, 1, query, time.Now().Add(-b.deadline))
		}()
	}
	defer func() {
		cancel()
		requests.Wait()
		b.workers.Wait()
	}()
	runSlow("first", "  same  !! ")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("generation did not start")
	}
	runSlow("same", "same!!")

	key := resultKey{1, sha256.Sum256([]byte("same"))}
	deadline := time.Now().Add(5 * time.Second)
	var current *job
	for {
		b.mu.Lock()
		current = b.jobs[key]
		joined := current != nil && current.clients == 2
		b.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("equivalent requests did not coalesce")
		}
		time.Sleep(time.Millisecond)
	}

	b.inline(ctx, "distinct", 1, "other!!", time.Now())
	b.inline(ctx, "another-user", 2, "same!!", time.Now())
	b.inline(ctx, "unlisted", 3, "same!!", time.Now())
	close(release)
	requests.Wait()

	for _, id := range []string{"distinct", "another-user"} {
		if got := events.answerFor(id); got != retryLater {
			t.Errorf("%s got %q, want retry status", id, got)
		}
	}
	for _, id := range []string{"first", "same", "unlisted"} {
		if got, ok := events.answers[id]; !ok || got != "" {
			t.Errorf("%s got %q, want an empty inline answer", id, got)
		}
	}
	if len(events.sent[1]) != 1 || events.sent[1][0] != "reply same" || calls.Load() != 1 {
		t.Fatalf("private deliveries: %v, generation calls: %d", events.sent, calls.Load())
	}

	b.inline(ctx, "cached", 1, "same!!", time.Now())
	if events.answerFor("cached") != "reply same" || calls.Load() != 1 || len(events.sent[1]) != 1 {
		t.Fatal("expected a cached inline result without a generation or another private delivery")
	}
	cached := b.results[key]
	if cached.expires.Sub(current.finishedAt) != 5*time.Minute {
		t.Fatal("cache should expire five minutes after the job completes")
	}

	b.inline(ctx, "other-user-after", 2, "same!!", time.Now())
	if events.answerFor("other-user-after") != "reply same" || calls.Load() != 2 || len(events.sent[2]) != 0 {
		t.Fatal("the second user should generate their own inline result")
	}

	cached.expires = time.Now()
	b.results[key] = cached
	b.inline(ctx, "after-expiry", 1, "same!!", time.Now())
	if calls.Load() != 3 || events.answerFor("after-expiry") != "reply same" {
		t.Fatal("an expired cache entry should trigger a new job")
	}
}

func TestGenerationTimeoutReportsErrorAndReleasesSlot(t *testing.T) {
	for _, test := range []struct {
		name    string
		private bool
	}{
		{"inline", false},
		{"private", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			b, events := newJobTestBot(func(ctx context.Context, query string) (string, error) {
				if query == "slow" {
					<-ctx.Done()
					return "", ctx.Err()
				}
				return "new reply", nil
			})
			defer b.workers.Wait()
			b.generationTimeout = 30 * time.Millisecond
			received := time.Now()
			if test.private {
				received = received.Add(-b.deadline)
			}
			b.inline(ctx, "timeout", 1, "slow!!", received)
			want := "Generation timed out. Try again."
			if test.private {
				if events.answerFor("timeout") != "" || len(events.sent[1]) != 1 || events.sent[1][0] != want {
					t.Fatalf("expected timeout sent privately, got %v and %v", events.answers, events.sent)
				}
			} else if events.answerFor("timeout") != want || len(events.sent) != 0 {
				t.Fatalf("expected inline timeout, got %v and %v", events.answers, events.sent)
			}
			b.inline(ctx, "next", 2, "next!!", time.Now())
			if events.answerFor("next") != "new reply" {
				t.Fatal("generation slot remained occupied after timeout")
			}
		})
	}
}

func TestCacheAfterPrivateDeliveryRequiresStart(t *testing.T) {
	ctx := context.Background()
	delivery := &recordedDelivery{err: errCannotMessage}
	calls := 0
	b := &bot{
		delivery: delivery, allowed: map[int64]bool{1: true},
		deadline: time.Second, singleJob: true, needsStart: map[int64]bool{},
		generate: func(context.Context, string) (string, error) {
			calls++
			return "reply", nil
		},
	}
	defer b.workers.Wait()

	b.inline(ctx, "late", 1, "same!!", time.Now().Add(-b.deadline))
	b.inline(ctx, "needs-start", 1, "same!!", time.Now())
	if !delivery.start || delivery.result != "" || calls != 1 {
		t.Fatal("expected Start before exposing a cached result")
	}

	delivery.err = nil
	b.start(ctx, 1)
	b.inline(ctx, "cached", 1, "same!!", time.Now())
	if delivery.start || delivery.result != "reply" || calls != 1 || len(delivery.messages) != 1 {
		t.Fatal("expected the cached result inline with no repeat private delivery")
	}
}
