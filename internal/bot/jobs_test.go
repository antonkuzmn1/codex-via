package bot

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

func (d *testEvents) Answer(_ context.Context, id string, results []InlineResult, start bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.answers[id] = firstResult(results)
	d.buttons[id] = start
	return nil
}

func (d *testEvents) Send(_ context.Context, userID int64, message, _ string) error {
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

func newJobTestBot(generate func(context.Context, string) (string, error)) (*Service, *testEvents) {
	events := &testEvents{
		answers: map[string]string{}, buttons: map[string]bool{}, sent: map[int64][]string{},
	}
	return New(Config{
		AllowedIDs: []int64{1, 2}, InlineDeadline: time.Second,
		GenerationTimeout: 5 * time.Second, SingleJob: true,
	}, events, generate), events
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
			b.HandleInline(ctx, id, 1, query, time.Now().Add(-b.deadline))
		}()
	}
	defer func() {
		cancel()
		requests.Wait()
		b.Wait()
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

	b.HandleInline(ctx, "distinct", 1, "other!!", time.Now())
	b.HandleInline(ctx, "another-user", 2, "same!!", time.Now())
	b.HandleInline(ctx, "unlisted", 3, "same!!", time.Now())
	close(release)
	requests.Wait()
	b.Wait()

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

	b.HandleInline(ctx, "cached", 1, "same!!", time.Now())
	if events.answerFor("cached") != "reply same" || calls.Load() != 1 || len(events.sent[1]) != 1 {
		t.Fatal("expected a cached inline result without a generation or another private delivery")
	}
	cached := b.results[key]
	if cached.expires.Sub(current.finishedAt) != 5*time.Minute {
		t.Fatal("cache should expire five minutes after the job completes")
	}

	b.HandleInline(ctx, "other-user-after", 2, "same!!", time.Now())
	if events.answerFor("other-user-after") != "reply same" || calls.Load() != 2 || len(events.sent[2]) != 0 {
		t.Fatal("the second user should generate their own inline result")
	}

	cached.expires = time.Now()
	b.results[key] = cached
	b.HandleInline(ctx, "after-expiry", 1, "same!!", time.Now())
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
			defer b.Wait()
			b.generationTimeout = 30 * time.Millisecond
			received := time.Now()
			if test.private {
				received = received.Add(-b.deadline)
			}
			b.HandleInline(ctx, "timeout", 1, "slow!!", received)
			b.Wait()
			want := "Generation timed out. Try again."
			if test.private {
				if events.answerFor("timeout") != "" || len(events.sent[1]) != 1 || events.sent[1][0] != want {
					t.Fatalf("expected timeout sent privately, got %v and %v", events.answers, events.sent)
				}
			} else if events.answerFor("timeout") != want || len(events.sent) != 0 {
				t.Fatalf("expected inline timeout, got %v and %v", events.answers, events.sent)
			}
			b.HandleInline(ctx, "next", 2, "next!!", time.Now())
			if events.answerFor("next") != "new reply" {
				t.Fatal("generation slot remained occupied after timeout")
			}
		})
	}
}

func TestCacheAfterPrivateDeliveryRequiresStart(t *testing.T) {
	ctx := context.Background()
	delivery := &recordedDelivery{err: ErrCannotMessage}
	calls := 0
	b := New(Config{AllowedIDs: []int64{1}, InlineDeadline: time.Second, SingleJob: true}, delivery,
		func(context.Context, string) (string, error) {
			calls++
			return "reply", nil
		})
	defer b.Wait()

	b.HandleInline(ctx, "late", 1, "same!!", time.Now().Add(-b.deadline))
	b.Wait()
	b.HandleInline(ctx, "needs-start", 1, "same!!", time.Now())
	if !delivery.start || delivery.result != "" || calls != 1 {
		t.Fatal("expected Start before exposing a cached result")
	}

	delivery.err = nil
	b.HandleStart(ctx, 1)
	b.HandleInline(ctx, "cached", 1, "same!!", time.Now())
	if delivery.start || delivery.result != "reply" || calls != 1 || len(delivery.messages) != 1 {
		t.Fatal("expected the cached result inline with no repeat private delivery")
	}
}
