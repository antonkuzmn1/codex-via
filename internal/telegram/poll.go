package telegram

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
)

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

// Poll receives updates until ctx is canceled, then waits for dispatched handlers.
func (t *Client) Poll(ctx context.Context, handleInline func(context.Context, string, int64, string, time.Time), handleStart func(context.Context, int64)) {
	var pending sync.WaitGroup
	defer pending.Wait()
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
			if ctx.Err() != nil {
				return
			}
			if u.ID < offset {
				continue
			}
			offset = u.ID + 1
			if u.Inline != nil {
				pending.Add(1)
				go func() {
					defer pending.Done()
					handleInline(ctx, u.Inline.ID, u.Inline.From.ID, u.Inline.Query, received)
				}()
			}
			if u.Message != nil && u.Message.Chat.Type == "private" {
				fields := strings.Fields(u.Message.Text)
				if len(fields) > 0 && fields[0] == "/start" {
					pending.Add(1)
					go func() {
						defer pending.Done()
						handleStart(ctx, u.Message.From.ID)
					}()
				}
			}
		}
	}
}
