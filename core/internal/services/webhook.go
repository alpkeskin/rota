package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// sendWebhook posts payload as JSON to rawURL with method (default POST).
//
// Telegram Bot API endpoints are detected by host and get a sendMessage call
// with telegramText instead, since Telegram won't accept a generic JSON
// payload (issue #31). For a group topic, configure the webhook URL as:
//
//	https://api.telegram.org/bot<TOKEN>/sendMessage?chat_id=<ID>&message_thread_id=<TOPIC_ID>
func sendWebhook(ctx context.Context, client *http.Client, method, rawURL string, payload any, telegramText string) error {
	if u, err := url.Parse(rawURL); err == nil && strings.EqualFold(u.Hostname(), "api.telegram.org") {
		return sendTelegram(ctx, client, u, telegramText)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal payload: %w", err)
	}
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Rota-AlertWatcher/1.0")
	return doWebhook(client, req, "webhook")
}

// sendTelegram sends text as a Telegram Bot API sendMessage call. chat_id
// (required) and optional message_thread_id are read from the URL's query
// string; the bot token stays in the URL path.
func sendTelegram(ctx context.Context, client *http.Client, u *url.URL, text string) error {
	q := u.Query()
	chatID := q.Get("chat_id")
	if chatID == "" {
		return fmt.Errorf("telegram webhook missing chat_id query parameter")
	}
	msg := map[string]any{"chat_id": chatID, "text": text}
	if tid := q.Get("message_thread_id"); tid != "" {
		msg["message_thread_id"] = tid
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal telegram message: %w", err)
	}

	// Telegram requires the bot token path segment to be prefixed with "bot"
	// (e.g. /bot<TOKEN>/sendMessage). Users commonly paste the token without it,
	// which makes the API return 404 — auto-correct it so the alert still works.
	path := u.Path
	if !strings.HasPrefix(path, "/bot") {
		path = "/bot" + strings.TrimPrefix(path, "/")
	}
	// Send to the bare endpoint: the query carried routing info now in the body.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.Scheme+"://"+u.Host+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build telegram request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return doWebhook(client, req, "telegram")
}

func doWebhook(client *http.Client, req *http.Request, what string) error {
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s request: %w", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("%s returned HTTP %d", what, resp.StatusCode)
	}
	return nil
}
