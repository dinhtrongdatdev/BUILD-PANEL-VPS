package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func server(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Client{Provider: Other, Base: s.URL + "/v1", Key: "key-123456", HTTP: s.Client()}
}

func TestChatSendsBackWhatTheModelSaid(t *testing.T) {
	const said = `{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","extra_content":{"google":{"thought_signature":"abc"}},"function":{"name":"look","arguments":"{\"a\":1}"}}]}`
	var got map[string]any
	n := 0
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer key-123456" {
			t.Errorf("request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		n++
		if n == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"tool_calls","message":`+said+`}],"usage":{"prompt_tokens":10,"completion_tokens":3,"cost":0.002}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[{"type":"text","text":"xong"}]}}]}`)
	})
	tools := []Tool{{Name: "look", Description: "x", Params: map[string]any{"type": "object"}}}
	msgs := []Message{{Role: "user", Content: "hỏi"}}
	r, err := c.Chat(context.Background(), "m", msgs, tools, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Calls) != 1 || r.Calls[0].Name != "look" || r.Calls[0].Args != `{"a":1}` || !r.Usage.Priced || r.Usage.Cost != 0.002 || r.Usage.In != 10 {
		t.Fatalf("%+v", r)
	}
	msgs = append(msgs, Message{Raw: r.Raw}, Message{Role: "tool", CallID: "c1", Content: "{}"})
	if r, err = c.Chat(context.Background(), "m", msgs, tools, true); err != nil || r.Text != "xong" {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Usage.In == 0 {
		t.Error("an answer without a count must be estimated")
	}
	back, _ := json.Marshal(got["messages"].([]any)[1])
	if !strings.Contains(string(back), `"thought_signature":"abc"`) {
		t.Errorf("sent back %s", back)
	}
	if got["tool_choice"] != "none" {
		t.Error("the last question must not allow tools")
	}
}

func TestChatRefusals(t *testing.T) {
	for _, k := range []struct {
		status int
		body   string
		want   string
	}{
		{401, `{"error":{"message":"bad key key-123456"}}`, "không nhận khóa API: bad key …"},
		{402, `{"error":{"message":"no credit"}}`, "hết tiền"},
		{404, `[{"error":{"message":"no model"}}]`, "Không có model này"},
		{400, `{"error":"schema"}`, "HTTP 400): schema"},
		{429, `{"error":{"message":"You exceeded your current quota"}}`, "hết hạn mức"},
		{200, `<html>`, "không trả lời theo chuẩn OpenAI"},
		{200, `{"choices":[]}`, "trả lời trống"},
	} {
		c := server(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(k.status)
			_, _ = io.WriteString(w, k.body)
		})
		_, err := c.Chat(context.Background(), "m", []Message{{Role: "user", Content: "x"}}, nil, false)
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Msg, k.want) || strings.Contains(e.Msg, "key-123456") {
			t.Errorf("%d: %v", k.status, err)
		}
	}
}

func TestChatAsksAgainOnce(t *testing.T) {
	n := 0
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		if n++; n == 1 {
			w.WriteHeader(503)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	})
	if r, err := c.Chat(context.Background(), "m", nil, nil, false); err != nil || r.Text != "ok" || n != 2 {
		t.Fatalf("%v %v %d", r, err, n)
	}
}

func TestModels(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"models/gemini-x"},{"id":"text-embedding-1"},{"id":"b","supported_parameters":["tools"]},{"id":"c","supported_parameters":["max_tokens"]}]}`)
	})
	c.Provider = Gemini
	got, err := c.Models(context.Background())
	if err != nil || strings.Join(got, ",") != "b,gemini-x" {
		t.Fatalf("%v %v", got, err)
	}
}

func TestRedact(t *testing.T) {
	r := NewRedactor([]string{"Tr0ng@123", "true", "production", "/www/wwwroot/shop", "postgres"})
	for in, secret := range map[string]string{
		`GET /login?user=a&password=hunter2&x=1`:                                 "hunter2",
		`DB_PASSWORD="my secret pass" DB_HOST=db`:                                "my secret pass",
		`{"apiKey": "abcd1234efgh"}`:                                             "abcd1234efgh",
		`'db_password' => 'abc def'`:                                             "abc def",
		`postgres://app:s3cr3tpw@127.0.0.1:5432/x`:                               "s3cr3tpw",
		`redis://:onlypass@127.0.0.1:6379`:                                       "onlypass",
		`Authorization: Bearer abcdefghijkl`:                                     "abcdefghijkl",
		`Cookie: a=b; sid=zzz`:                                                   "zzz",
		`jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0.c2lnbmF0dXJl end`:             "eyJ",
		`key sk-proj-abcdefghijklmnopqrstu`:                                      "abcdefghijklmnop",
		`dùng Tr0ng@123 để vào`:                                                  "Tr0ng@123",
		`mail trongdat@example.com lỗi`:                                          "trongdat",
		`hash 9f86d081884c7d659a2feaa0c55ad015 seen`:                             "9f86d081",
		`card 4111 1111 1111 1111 ok`:                                            "4111 1111",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----": "MIIabc",
	} {
		if out := r.Text(in); strings.Contains(out, secret) || !strings.Contains(out, "…") && !strings.Contains(out, Hidden) {
			t.Errorf("%q -> %q", in, out)
		}
	}
	for _, in := range []string{
		`203.0.113.9 - - [24/Dec/2026:10:00:00 +0700] "GET /gio-hang?page=2 HTTP/2.0" 502 157 "-" "Mozilla/5.0 (X11; Linux x86_64)"`,
		`SELECT * FROM orders WHERE customer_id = ? ORDER BY created_at`,
		`environment is production, folder /www/wwwroot/shop, user postgres`,
		`FATAL ERROR: Reached heap limit Allocation failed - JavaScript heap out of memory`,
		`https://shop.vn:8443/a/b`,
		`wp-content/plugins/woocommerce-gateway-stripe-extension/index.php`,
	} {
		if out := r.Text(in); out != in {
			t.Errorf("changed %q -> %q", in, out)
		}
	}
	if !strings.Contains(r.Text("password: a"), "password: ") {
		t.Error("the name of the secret should stay")
	}
}
