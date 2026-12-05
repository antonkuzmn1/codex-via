package telegram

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

	"codex-via/internal/bot"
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
		method := strings.TrimPrefix(r.URL.Path, "/bottest-token/")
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
	api := New("test-token", client)
	var generated atomic.Int32
	service := bot.New(bot.Config{
		AllowedIDs: []int64{1}, InlineDeadline: 500 * time.Millisecond,
	}, api, func(ctx context.Context, prompt string) (string, error) {
		generated.Add(1)
		if prompt == "slow" {
			select {
			case <-releaseSlow:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "reply " + prompt, nil
	})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		api.Poll(ctx, service.HandleInline, service.HandleStart)
	}()
	defer func() {
		cancel()
		<-stopped
		service.Wait()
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
				message := req.args["text"].(string)
				if message == "reply slow" || message == "reply expired" {
					markup, ok := req.args["reply_markup"].(map[string]any)
					if !ok {
						t.Fatal("missing share button on private reply")
					}
					rows := markup["inline_keyboard"].([]any)
					button := rows[0].([]any)[0].(map[string]any)
					chooser := button["switch_inline_query_chosen_chat"].(map[string]any)
					query := chooser["query"].(string)
					if !strings.HasPrefix(query, "reply:") || chooser["allow_user_chats"] != true || chooser["allow_group_chats"] != true {
						t.Fatalf("unexpected chat chooser: %v", chooser)
					}
				}
				messages[message]++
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
	service.Wait()
	select {
	case req := <-requests:
		t.Errorf("unexpected extra request: %s %v", req.method, req.args)
	default:
	}
}

func TestTelegramPollingAfterRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	const update = `{"ok":true,"result":[{"update_id":1,"inline_query":{"id":"query","query":"hello!!","from":{"id":1}}}]}`
	start := func(generate func(context.Context, string) (string, error)) (<-chan string, func()) {
		t.Helper()
		pollCtx, stop := context.WithCancel(ctx)
		answers := make(chan string, 1)
		var sentUpdate bool
		api := New("test-token", &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
			response := httptest.NewRecorder()
			switch req.URL.Path {
			case "/bottest-token/getUpdates":
				if sentUpdate {
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				sentUpdate = true
				fmt.Fprint(response, update)
			case "/bottest-token/answerInlineQuery":
				var answer struct {
					Results []inlineArticle `json:"results"`
				}
				if err := json.NewDecoder(req.Body).Decode(&answer); err != nil {
					t.Error(err)
				}
				if len(answer.Results) == 1 {
					answers <- answer.Results[0].Content.Text
				}
				fmt.Fprint(response, `{"ok":true,"result":true}`)
			default:
				t.Errorf("unexpected Telegram request: %s", req.URL.Path)
				response.WriteHeader(http.StatusBadRequest)
			}
			return response.Result(), nil
		})})
		service := bot.New(bot.Config{
			AllowedIDs: []int64{1}, InlineDeadline: 2 * time.Second,
			GenerationTimeout: time.Minute, SingleJob: true,
		}, api, generate)
		stopped := make(chan struct{})
		go func() {
			api.Poll(pollCtx, service.HandleInline, service.HandleStart)
			service.Wait()
			close(stopped)
		}()
		stopAndWait := func() {
			t.Helper()
			stop()
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Error("service did not stop")
			}
		}
		t.Cleanup(stopAndWait)
		return answers, stopAndWait
	}

	generating := make(chan struct{})
	_, stop := start(func(ctx context.Context, prompt string) (string, error) {
		close(generating)
		<-ctx.Done()
		return "", ctx.Err()
	})
	select {
	case <-generating:
	case <-ctx.Done():
		t.Fatal("generation did not start before restart")
	}
	stop()

	// Telegram can return the same update if the previous poll was interrupted.
	answers, _ := start(func(_ context.Context, prompt string) (string, error) {
		return "reply " + prompt, nil
	})
	select {
	case answer := <-answers:
		if answer != "reply hello" {
			t.Errorf("reply after restart = %q, want %q", answer, "reply hello")
		}
	case <-ctx.Done():
		t.Fatal("the restarted service did not answer the inline request")
	}
}
