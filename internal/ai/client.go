// Package ai speaks the chat API that OpenAI made and OpenRouter, Google
// Gemini and many others also answer: a list of messages goes out with the
// tools the model may ask for, and an answer or a request for tools comes
// back. It also takes secrets out of what is sent.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The providers, and where each answers. Other: an address of the
// administrator's own.
const (
	OpenAI     = "openai"
	OpenRouter = "openrouter"
	Gemini     = "gemini"
	Other      = "other"
)

var bases = map[string]string{
	OpenAI:     "https://api.openai.com/v1",
	OpenRouter: "https://openrouter.ai/api/v1",
	Gemini:     "https://generativelanguage.googleapis.com/v1beta/openai",
}

// Base is the address of a provider ("" for Other and what is not known).
func Base(provider string) string { return bases[provider] }

const (
	maxAnswer = 8000    // tokens of one answer, thinking included
	maxReply  = 8 << 20 // bytes read of a reply
	maxModels = 1000
)

// Client is one provider with one key.
type Client struct {
	Provider string
	Base     string // without the slash at its end
	Key      string
	HTTP     *http.Client
}

// Tool is a function the model may ask for. Params is its JSON schema.
type Tool struct {
	Name        string
	Description string
	Params      map[string]any
}

// Message is one line of the conversation. Raw, when not nil, is sent as it
// is: what a provider answered goes back to it untouched, with the
// signatures some put beside their tool calls.
type Message struct {
	Role    string // system, user, assistant, tool
	Content string
	CallID  string // of the call a tool message answers
	Raw     json.RawMessage
}

func (m Message) MarshalJSON() ([]byte, error) {
	if m.Raw != nil {
		return m.Raw, nil
	}
	v := map[string]any{"role": m.Role, "content": m.Content}
	if m.CallID != "" {
		v["tool_call_id"] = m.CallID
	}
	return json.Marshal(v)
}

// Call is one tool the model asks for. Args is JSON, as the model wrote it:
// it may be wrong in every way.
type Call struct {
	ID   string
	Name string
	Args string
}

// Usage is what one answer took. Cost is in USD; Priced tells whether the
// provider said it.
type Usage struct {
	In     int64
	Out    int64
	Cost   float64
	Priced bool
}

// Reply is one answer.
type Reply struct {
	Text  string
	Calls []Call
	Raw   json.RawMessage // the message, to send back
	Cut   bool            // stopped at the limit of its length
	Usage Usage
}

// Error is a refusal, told in words for the administrator.
type Error struct {
	Status int
	Msg    string
	retry  time.Duration // 0 = asking again does not help
}

func (e *Error) Error() string { return e.Msg }

// Chat sends the conversation and waits for the answer. final: the model
// has to answer now, without asking for more.
func (c *Client) Chat(ctx context.Context, model string, msgs []Message, tools []Tool, final bool) (*Reply, error) {
	body := map[string]any{"model": model, "messages": msgs}
	if len(tools) > 0 {
		list := make([]any, 0, len(tools))
		for _, t := range tools {
			list = append(list, map[string]any{"type": "function", "function": map[string]any{
				"name": t.Name, "description": t.Description, "parameters": t.Params}})
		}
		body["tools"] = list
		if final {
			body["tool_choice"] = "none"
		}
	}
	switch c.Provider {
	case OpenAI:
		body["max_completion_tokens"], body["store"] = maxAnswer, false
	case OpenRouter:
		// Only providers that keep nothing of what they are sent, and that
		// know tools: without the second, one that does not simply leaves
		// them out.
		body["max_tokens"] = maxAnswer
		body["provider"] = map[string]any{"data_collection": "deny", "require_parameters": true}
	default:
		body["max_tokens"] = maxAnswer
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var r struct {
		Choices []struct {
			Message json.RawMessage `json:"message"`
			Finish  string          `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			In   int64    `json:"prompt_tokens"`
			Out  int64    `json:"completion_tokens"`
			Cost *float64 `json:"cost"`
		} `json:"usage"`
	}
	for try := 0; ; try++ {
		err = c.do(ctx, http.MethodPost, "/chat/completions", b, &r)
		var e *Error
		if err == nil || try > 0 || !errors.As(err, &e) || e.retry == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(e.retry):
		}
	}
	if err != nil {
		return nil, err
	}
	if len(r.Choices) == 0 {
		return nil, &Error{Msg: "Nhà cung cấp trả lời trống"}
	}
	var m struct {
		Content json.RawMessage `json:"content"`
		Refusal string          `json:"refusal"`
		Calls   []struct {
			ID       string `json:"id"`
			Function struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
	}
	raw := r.Choices[0].Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, &Error{Msg: "Câu trả lời của nhà cung cấp không đúng chuẩn OpenAI"}
	}
	out := &Reply{Text: text(m.Content), Raw: raw, Cut: r.Choices[0].Finish == "length",
		Usage: Usage{In: r.Usage.In, Out: r.Usage.Out}}
	if out.Text == "" {
		out.Text = m.Refusal
	}
	if r.Usage.Cost != nil && *r.Usage.Cost >= 0 {
		out.Usage.Cost, out.Usage.Priced = *r.Usage.Cost, true
	}
	if out.Usage.In+out.Usage.Out <= 0 {
		// One that does not count still has to stay within the day's limit.
		out.Usage.In, out.Usage.Out = int64(len(b)/4), int64(len(raw)/4)
	}
	for _, k := range m.Calls {
		args := string(k.Function.Args)
		var s string
		if json.Unmarshal(k.Function.Args, &s) == nil {
			args = s // the standard: JSON inside a string
		}
		out.Calls = append(out.Calls, Call{ID: k.ID, Name: k.Function.Name, Args: args})
	}
	return out, nil
}

// text reads a content that is a string or a list of parts.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &parts)
	for _, p := range parts {
		s += p.Text
	}
	return strings.TrimSpace(s)
}

// Models lists what the key can use, by name.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	var r struct {
		Data []struct {
			ID     string   `json:"id"`
			Params []string `json:"supported_parameters"` // OpenRouter
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, "/models", nil, &r); err != nil {
		return nil, err
	}
	out := []string{}
	for _, m := range r.Data {
		id := strings.TrimPrefix(m.ID, "models/") // Gemini
		if id == "" || len(id) > 200 || m.Params != nil && !slices.Contains(m.Params, "tools") {
			continue
		}
		if c.Provider != Other && !chats(id) {
			continue
		}
		out = append(out, id)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), maxModels)], nil
}

// chats tells the models that answer in text from those for pictures,
// sound and search, by their name.
func chats(id string) bool {
	id = strings.ToLower(id)
	for _, w := range []string{"embed", "whisper", "tts", "dall-e", "image", "audio", "realtime", "moderation", "transcribe",
		"imagen", "veo", "sora", "live", "aqa", "babbage", "davinci", "lyria", "robotics", "computer-use"} {
		if strings.Contains(id, w) {
			return false
		}
	}
	return true
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, out any) error {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return &Error{Msg: "Địa chỉ của nhà cung cấp không hợp lệ"}
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return &Error{Msg: "Không kết nối được tới nhà cung cấp: " + clip(err.Error(), 200)}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(b) > maxReply {
		return &Error{Msg: "Không đọc được câu trả lời của nhà cung cấp"}
	}
	// OpenRouter tells a provider's failure inside a 200.
	if msg := said(b); resp.StatusCode != http.StatusOK || msg != "" {
		return c.refused(resp, msg)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return &Error{Msg: "Địa chỉ này không trả lời theo chuẩn OpenAI"}
	}
	return nil
}

// said is the message of an error, in the shapes seen: an object, a list
// with one (Gemini), or a plain string.
func said(b []byte) string {
	type shape struct {
		Error json.RawMessage `json:"error"`
	}
	var one shape
	if json.Unmarshal(b, &one) != nil {
		var many []shape
		if json.Unmarshal(b, &many) != nil || len(many) == 0 {
			return ""
		}
		one = many[0]
	}
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(one.Error, &e) == nil && e.Message != "" {
		return e.Message
	}
	var s string
	_ = json.Unmarshal(one.Error, &s)
	return s
}

func (c *Client) refused(resp *http.Response, said string) *Error {
	e := &Error{Status: resp.StatusCode}
	if c.Key != "" {
		said = strings.ReplaceAll(said, c.Key, "…")
	}
	said = clip(strings.Join(strings.Fields(said), " "), 300)
	low := strings.ToLower(said)
	switch s := resp.StatusCode; {
	case s == http.StatusUnauthorized, s == http.StatusForbidden, s == http.StatusBadRequest && strings.Contains(low, "api key"):
		e.Msg = "Nhà cung cấp không nhận khóa API"
	case s == http.StatusPaymentRequired:
		e.Msg = "Tài khoản ở nhà cung cấp đã hết tiền"
	case s == http.StatusNotFound:
		e.Msg = "Không có model này, hoặc địa chỉ API không đúng"
	case s == http.StatusTooManyRequests:
		e.Msg = "Nhà cung cấp đang giới hạn: hỏi quá nhanh hoặc đã hết hạn mức"
		if !strings.Contains(low, "quota") {
			e.retry = retryAfter(resp.Header.Get("Retry-After"))
		}
	case s >= 500, s == http.StatusOK:
		e.Msg = "Nhà cung cấp đang lỗi"
		e.retry = retryAfter(resp.Header.Get("Retry-After"))
	case s >= 300 && s < 400:
		e.Msg = "Địa chỉ API chuyển sang nơi khác, hãy nhập địa chỉ cuối cùng"
	default:
		e.Msg = fmt.Sprintf("Nhà cung cấp từ chối (HTTP %d)", s)
	}
	if said != "" {
		e.Msg += ": " + said
	}
	return e
}

// retryAfter waits what was asked for; asked for longer, it is no use.
func retryAfter(h string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || n < 2 {
		return 2 * time.Second
	}
	if n > 15 {
		return 0
	}
	return time.Duration(n) * time.Second
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
