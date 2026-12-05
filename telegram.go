package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

type telegram struct {
	endpoint string
	client   *http.Client
}

type update struct {
	ID     int64 `json:"update_id"`
	Inline *struct {
		ID    string `json:"id"`
		Query string `json:"query"`
		From  struct {
			ID int64 `json:"id"`
		} `json:"from"`
	} `json:"inline_query"`
	Message *struct {
		Text string `json:"text"`
		From struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Chat struct {
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

func (t *telegram) poll(ctx context.Context, b *bot) {
	var pending sync.WaitGroup
	defer func() {
		pending.Wait()
		b.workers.Wait()
	}()
	var offset int64
	connected := false
	for ctx.Err() == nil {
		var updates []update
		err := t.call(ctx, "getUpdates", map[string]any{
			"offset": offset, "timeout": 30, "allowed_updates": []string{"inline_query", "message"},
		}, &updates)
		received := time.Now()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			connected = false
			log.Printf("Telegram polling failed: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		if !connected {
			log.Print("Telegram long polling is active")
			connected = true
		}
		for _, u := range updates {
			if u.ID < offset {
				continue
			}
			offset = u.ID + 1
			if u.Inline != nil {
				pending.Add(1)
				go func() {
					defer pending.Done()
					b.inline(ctx, u.Inline.ID, u.Inline.From.ID, u.Inline.Query, received)
				}()
			}
			if u.Message != nil && u.Message.Chat.Type == "private" {
				fields := strings.Fields(u.Message.Text)
				if len(fields) > 0 && fields[0] == "/start" {
					pending.Add(1)
					go func() {
						defer pending.Done()
						b.start(ctx, u.Message.From.ID)
					}()
				}
			}
		}
	}
}

type inlineArticle struct {
	Type    string        `json:"type"`
	ID      string        `json:"id"`
	Title   string        `json:"title"`
	Content inlineContent `json:"input_message_content"`
}

type inlineContent struct {
	Text string `json:"message_text"`
}

func (t *telegram) answer(ctx context.Context, id, result string, start bool) error {
	results := []inlineArticle{}
	if result != "" {
		results = append(results, inlineArticle{
			Type: "article", ID: "reply", Title: "Use this reply", Content: inlineContent{Text: result},
		})
	}
	args := map[string]any{
		"inline_query_id": id, "results": results, "is_personal": true, "cache_time": 0,
	}
	if start {
		args["button"] = map[string]string{"text": "Start", "start_parameter": "inline"}
	}
	return t.call(ctx, "answerInlineQuery", args, nil)
}

func (t *telegram) send(ctx context.Context, userID int64, message string) error {
	return t.call(ctx, "sendMessage", map[string]any{"chat_id": userID, "text": message}, nil)
}

func (t *telegram) call(ctx context.Context, method string, args map[string]any, result any) error {
	payload, err := json.Marshal(args)
	if err != nil {
		return errors.New("cannot encode Telegram request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint+method, bytes.NewReader(payload))
	if err != nil {
		return errors.New("cannot create Telegram request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return errors.New("Telegram request failed")
	}
	defer resp.Body.Close()

	var reply struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		return errors.New("invalid Telegram response")
	}
	if !reply.OK {
		description := strings.ToLower(reply.Description)
		switch {
		case method == "answerInlineQuery" && (strings.Contains(description, "query is too old") ||
			strings.Contains(description, "query_id_invalid") || strings.Contains(description, "query id is invalid")):
			return errInlineExpired
		case method == "sendMessage" && (resp.StatusCode == http.StatusForbidden ||
			strings.Contains(description, "chat not found") || strings.Contains(description, "can't initiate conversation")):
			return errCannotMessage
		default:
			return fmt.Errorf("Telegram rejected request (HTTP %d)", resp.StatusCode)
		}
	}
	if result != nil && json.Unmarshal(reply.Result, result) != nil {
		return errors.New("invalid Telegram result")
	}
	return nil
}
