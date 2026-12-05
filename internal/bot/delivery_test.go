package bot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func firstResult(results []InlineResult) string {
	if len(results) == 0 {
		return ""
	}
	return results[0].Text
}

type recordedDelivery struct {
	messages []string
	result   string
	start    bool
	err      error
}

func (d *recordedDelivery) Answer(_ context.Context, _ string, results []InlineResult, start bool) error {
	d.result, d.start = firstResult(results), start
	return nil
}

func (d *recordedDelivery) Send(_ context.Context, _ int64, message, _ string) error {
	if d.err != nil {
		return d.err
	}
	d.messages = append(d.messages, message)
	return nil
}

func TestOversizedPrivateCopyAndStartButton(t *testing.T) {
	ctx := context.Background()
	d := &recordedDelivery{err: ErrCannotMessage}
	result := strings.Repeat("a", 4095) + "🙂\n"
	calls := 0
	b := New(Config{AllowedIDs: []int64{1}, InlineDeadline: time.Second}, d,
		func(context.Context, string) (string, error) {
			calls++
			return result, nil
		})
	b.HandleInline(ctx, "1", 1, "long!!", time.Now())
	b.Wait()
	b.HandleInline(ctx, "2", 1, "long!!", time.Now())
	if !d.start || d.result != "" || calls != 1 {
		t.Fatal("expected Start button after private delivery failure")
	}

	d.err = nil
	b.HandleStart(ctx, 1)
	d.messages = nil
	b.HandleInline(ctx, "3", 1, "long!!", time.Now())
	b.Wait()
	if d.start || d.result != "" || len(d.messages) != 2 || strings.Join(d.messages, "") != result {
		t.Fatal("expected the complete result split across two private messages")
	}
	b.HandleInline(ctx, "4", 1, " long !! ", time.Now())
	if d.result != "See the full reply in your private chat with this bot." || calls != 2 || len(d.messages) != 2 {
		t.Fatal("expected a reference to the existing private copy")
	}
}

type stalledInlineDelivery struct {
	inlineStarted chan time.Time
	releaseInline chan struct{}
	privateReply  chan string
}

func (d *stalledInlineDelivery) Answer(ctx context.Context, _ string, results []InlineResult, start bool) error {
	deadline, _ := ctx.Deadline()
	d.inlineStarted <- deadline
	<-d.releaseInline
	return ctx.Err()
}

func (d *stalledInlineDelivery) Send(_ context.Context, _ int64, message, _ string) error {
	d.privateReply <- message
	return nil
}

func TestPrivateDeliveryDoesNotWaitForStalledEmptyInlineAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	d := &stalledInlineDelivery{
		inlineStarted: make(chan time.Time, 1),
		releaseInline: make(chan struct{}),
		privateReply:  make(chan string, 1),
	}
	generate := make(chan struct{})
	b := New(Config{AllowedIDs: []int64{1}, InlineDeadline: time.Second}, d,
		func(ctx context.Context, _ string) (string, error) {
			select {
			case <-generate:
				return "ready", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		b.HandleInline(ctx, "stalled", 1, "reply!!", time.Now().Add(-2*time.Second))
	}()
	defer func() {
		cancel()
		close(d.releaseInline)
		<-finished
		b.Wait()
	}()

	select {
	case deadline := <-d.inlineStarted:
		if remaining := time.Until(deadline); remaining <= 0 || remaining > inlineRequestTimeout {
			t.Fatalf("expected a live, short request deadline, remaining %v", remaining)
		}
	case <-ctx.Done():
		t.Fatal("empty inline answer was not attempted")
	}
	close(generate)

	select {
	case reply := <-d.privateReply:
		if reply != "ready" {
			t.Fatalf("unexpected private reply %q", reply)
		}
	case <-ctx.Done():
		t.Fatal("private delivery waited for the stalled inline answer")
	}
}

type timedOutInlineDelivery struct {
	stalledInlineDelivery
	result string
}

func (d *timedOutInlineDelivery) Answer(ctx context.Context, _ string, results []InlineResult, _ bool) error {
	d.result = firstResult(results)
	<-ctx.Done()
	return errors.New("Telegram request failed")
}

func TestPrivateDeliveryAfterPopulatedInlineRequestTimesOut(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	d := &timedOutInlineDelivery{}
	d.privateReply = make(chan string, 1)
	b := New(Config{AllowedIDs: []int64{1}, InlineDeadline: 500 * time.Millisecond}, d,
		func(context.Context, string) (string, error) {
			return "ready", nil
		})

	b.HandleInline(ctx, "stalled", 1, "reply!!", time.Now())
	b.Wait()
	if err := ctx.Err(); err != nil {
		t.Fatalf("the request did not time out before the parent context: %v", err)
	}
	if d.result != "ready" {
		t.Fatalf("expected a populated inline attempt, got %q", d.result)
	}
	select {
	case reply := <-d.privateReply:
		if reply != "ready" {
			t.Fatalf("unexpected private reply %q", reply)
		}
	default:
		t.Fatal("expected private delivery after the inline request timed out")
	}
}
