package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"codex-via/internal/bot"
)

type Client struct {
	endpoint string
	client   *http.Client
}

func New(token string, client *http.Client) *Client {
	return &Client{
		endpoint: "https://api.telegram.org/bot" + token + "/",
		client:   client,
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

func (t *Client) Answer(ctx context.Context, id, result string, start bool) error {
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

func (t *Client) Send(ctx context.Context, userID int64, message string) error {
	return t.call(ctx, "sendMessage", map[string]any{"chat_id": userID, "text": message}, nil)
}

func (t *Client) call(ctx context.Context, method string, args map[string]any, result any) error {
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
			return bot.ErrInlineExpired
		case method == "sendMessage" && (resp.StatusCode == http.StatusForbidden ||
			strings.Contains(description, "chat not found") || strings.Contains(description, "can't initiate conversation")):
			return bot.ErrCannotMessage
		default:
			return fmt.Errorf("Telegram rejected request (HTTP %d)", resp.StatusCode)
		}
	}
	if result != nil && json.Unmarshal(reply.Result, result) != nil {
		return errors.New("invalid Telegram result")
	}
	return nil
}
