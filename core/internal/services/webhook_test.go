package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// recorder answers every request with 200 and keeps the last one.
type recorder struct {
	req  *http.Request
	body string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(req.Body)
	r.req, r.body = req, string(b)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
}

func TestSendWebhook(t *testing.T) {
	rec := &recorder{}
	client := &http.Client{Transport: rec}
	ctx := context.Background()

	if err := sendWebhook(ctx, client, "", "https://hooks.example.com/x", map[string]int{"a": 1}, "text"); err != nil {
		t.Fatal(err)
	}
	if rec.req.Method != "POST" || rec.req.Header.Get("Content-Type") != "application/json" || rec.body != `{"a":1}` {
		t.Errorf("generic webhook: %s %q %q", rec.req.Method, rec.req.Header.Get("Content-Type"), rec.body)
	}

	if err := sendWebhook(ctx, client, "GET", "https://api.telegram.org/TOKEN/sendMessage?chat_id=5&message_thread_id=9", map[string]int{"a": 1}, "hello"); err != nil {
		t.Fatal(err)
	}
	var msg map[string]string
	_ = json.Unmarshal([]byte(rec.body), &msg)
	if rec.req.Method != "POST" || rec.req.URL.String() != "https://api.telegram.org/botTOKEN/sendMessage" ||
		msg["chat_id"] != "5" || msg["message_thread_id"] != "9" || msg["text"] != "hello" {
		t.Errorf("telegram: %s %s %v", rec.req.Method, rec.req.URL, msg)
	}
	if err := sendWebhook(ctx, client, "", "https://api.telegram.org/botT/sendMessage", nil, "x"); err == nil {
		t.Error("telegram without chat_id must fail")
	}
}
