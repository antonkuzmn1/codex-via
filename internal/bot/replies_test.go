package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type replyRecorder struct {
	results []InlineResult
	query   string
	sent    int
}

func (d *replyRecorder) Answer(_ context.Context, _ string, results []InlineResult, _ bool) error {
	d.results = results
	return nil
}

func (d *replyRecorder) Send(_ context.Context, _ int64, _, query string) error {
	d.query = query
	d.sent++
	return nil
}

func TestShareAndListSavedReplies(t *testing.T) {
	ctx := context.Background()
	d := &replyRecorder{}
	calls := 0
	b := New(Config{AllowedIDs: []int64{1, 2}, InlineDeadline: time.Second}, d,
		func(_ context.Context, prompt string) (string, error) {
			calls++
			return "reply " + prompt, nil
		})

	b.HandleInline(ctx, "1", 1, "slow!!", time.Now().Add(-2*time.Second))
	b.Wait()
	query := d.query
	if !strings.HasPrefix(query, sharePrefix) || strings.Contains(query, "slow") || d.sent != 1 {
		t.Fatal("expected one private reply with an opaque share query")
	}
	b.HandleInline(ctx, "2", 1, query, time.Now())
	if firstResult(d.results) != "reply slow" {
		t.Fatal("owner could not retrieve the shared reply")
	}
	for _, userID := range []int64{2, 3} {
		for _, q := range []string{query, ""} {
			b.HandleInline(ctx, "foreign", userID, q, time.Now())
			if len(d.results) != 0 {
				t.Fatal("another user saw a saved reply")
			}
		}
	}
	b.HandleInline(ctx, "recent-slow", 1, "", time.Now())
	if firstResult(d.results) != "reply slow" || calls != 1 || d.sent != 1 {
		t.Fatal("saved reply lookup should not regenerate or send privately")
	}

	for i := 0; i < recentLimit+1; i++ {
		b.HandleInline(ctx, "fast", 1, fmt.Sprintf("fast %d!!", i), time.Now())
	}
	b.HandleInline(ctx, "recent-many", 1, "", time.Now())
	if len(d.results) != recentLimit || firstResult(d.results) != "reply fast 5" || d.results[4].Text != "reply fast 1" {
		t.Fatalf("unexpected recent replies: %v", d.results)
	}
	for key, saved := range b.results {
		if sharePrefix+saved.id == query {
			saved.expires = time.Now().Add(-time.Second)
			b.results[key] = saved
		}
	}
	b.HandleInline(ctx, "expired", 1, query, time.Now())
	if len(d.results) != 0 || calls != recentLimit+2 || d.sent != 1 {
		t.Fatal("expired share should return no reply and should not start a generation")
	}
}
