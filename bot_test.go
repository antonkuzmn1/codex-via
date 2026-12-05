package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestTelegramPolling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	type request struct {
		method string
		args   map[string]any
	}
	requests := make(chan request, 16)
	releaseSlow := make(chan struct{})
	var polls atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		method := strings.TrimPrefix(r.URL.Path, "/")
		if method == "getUpdates" {
			switch polls.Add(1) {
			case 1:
				if args["timeout"].(float64) <= 0 {
					t.Error("expected positive polling timeout")
				}
				fmt.Fprint(w, `{"ok":true,"result":[
					{"update_id":1,"message":{"text":"/start","from":{"id":1},"chat":{"type":"private"}}},
					{"update_id":2,"message":{"text":"/start","from":{"id":2},"chat":{"type":"private"}}},
					{"update_id":3,"inline_query":{"id":"slow","query":"slow!!","from":{"id":1}}},
					{"update_id":4,"inline_query":{"id":"denied","query":"fast!!","from":{"id":2}}},
					{"update_id":5,"inline_query":{"id":"incomplete","query":"fast","from":{"id":1}}},
					{"update_id":6,"inline_query":{"id":"empty","query":" !! ","from":{"id":1}}}
				]}`)
			case 2:
				if args["offset"] != float64(7) {
					t.Errorf("unexpected offset %v", args["offset"])
				}
				fmt.Fprint(w, `{"ok":true,"result":[
					{"update_id":3,"inline_query":{"id":"replayed","query":"slow!!","from":{"id":1}}},
					{"update_id":7,"inline_query":{"id":"fast","query":"  fast  !! ","from":{"id":1}}},
					{"update_id":8,"inline_query":{"id":"expired","query":"expired!!","from":{"id":1}}}
				]}`)
			default:
				<-r.Context().Done()
			}
			return
		}

		requests <- request{method, args}
		if args["inline_query_id"] == "expired" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"ok":false,"description":"Bad Request: query is too old"}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	})
	client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return recorder.Result(), nil
	})}
	api := &telegram{endpoint: "https://telegram.test/", client: client}
	var generated atomic.Int32
	b := &bot{
		delivery: api, allowed: map[int64]bool{1: true}, deadline: 500 * time.Millisecond,
		generate: func(ctx context.Context, prompt string) (string, error) {
			generated.Add(1)
			if prompt == "slow" {
				select {
				case <-releaseSlow:
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			return "reply " + prompt, nil
		},
		needsStart: map[int64]bool{},
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		api.poll(ctx, b)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	answers := make(map[string]int)
	messages := make(map[string]int)
	for range 9 {
		select {
		case req := <-requests:
			switch req.method {
			case "answerInlineQuery":
				id := req.args["inline_query_id"].(string)
				results := req.args["results"].([]any)
				if req.args["is_personal"] != true || req.args["cache_time"] != float64(0) {
					t.Errorf("unexpected answer settings for %s", id)
				}
				answers[id] = len(results)
				if id == "slow" {
					close(releaseSlow)
				}
				if id == "fast" && len(results) == 1 {
					content := results[0].(map[string]any)["input_message_content"].(map[string]any)
					if content["message_text"] != "reply fast" || content["parse_mode"] != nil {
						t.Errorf("unexpected inline result: %v", content)
					}
				}
			case "sendMessage":
				if req.args["chat_id"] != float64(1) || req.args["parse_mode"] != nil {
					t.Errorf("unexpected private delivery: %v", req.args)
				}
				messages[req.args["text"].(string)]++
			default:
				t.Errorf("unexpected method %s", req.method)
			}
		case <-ctx.Done():
			t.Fatalf("timed out with answers %v and messages %v", answers, messages)
		}
	}
	for id, count := range map[string]int{"fast": 1, "expired": 1, "slow": 0, "denied": 0, "incomplete": 0, "empty": 0} {
		if got, ok := answers[id]; !ok || got != count {
			t.Errorf("unexpected answer for %s: %v", id, answers)
		}
	}
	if len(messages) != 3 || messages["reply slow"] != 1 || messages["reply expired"] != 1 {
		t.Errorf("unexpected private messages: %v", messages)
	}
	if generated.Load() != 3 {
		t.Errorf("generation calls = %d, want 3", generated.Load())
	}
	cancel()
	<-stopped
	select {
	case req := <-requests:
		t.Errorf("unexpected extra request: %s %v", req.method, req.args)
	default:
	}

}

type recordedDelivery struct {
	messages []string
	result   string
	start    bool
	err      error
}

func (d *recordedDelivery) answer(_ context.Context, _, result string, start bool) error {
	d.result, d.start = result, start
	return nil
}

func (d *recordedDelivery) send(_ context.Context, _ int64, message string) error {
	if d.err != nil {
		return d.err
	}
	d.messages = append(d.messages, message)
	return nil
}

func TestOversizedPrivateCopyAndStartButton(t *testing.T) {
	ctx := context.Background()
	d := &recordedDelivery{err: errCannotMessage}
	result := strings.Repeat("a", 4095) + "🙂\n"
	calls := 0
	b := &bot{
		delivery: d, allowed: map[int64]bool{1: true}, deadline: time.Second,
		generate: func(context.Context, string) (string, error) {
			calls++
			return result, nil
		},
		needsStart: map[int64]bool{},
	}
	b.inline(ctx, "1", 1, "long!!", time.Now())
	b.inline(ctx, "2", 1, "long!!", time.Now())
	if !d.start || d.result != "" || calls != 1 {
		t.Fatal("expected Start button after private delivery failure")
	}

	d.err = nil
	b.start(ctx, 1)
	d.messages = nil
	b.inline(ctx, "3", 1, "long!!", time.Now())
	if d.start || d.result != "" || len(d.messages) != 2 || strings.Join(d.messages, "") != result {
		t.Fatal("expected the complete result split across two private messages")
	}
	b.inline(ctx, "4", 1, " long !! ", time.Now())
	if d.result != "See the full reply in your private chat with this bot." || calls != 2 || len(d.messages) != 2 {
		t.Fatal("expected a reference to the existing private copy")
	}
}
