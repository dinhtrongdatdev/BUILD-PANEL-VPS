// Package notify sends the panel's alerts: to a Telegram chat through a bot
// of the administrator's, and by email through their SMTP server.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"
)

// telegramAPI is replaced in tests.
var telegramAPI = "https://api.telegram.org"

const telegramMax = 4000 // characters; Telegram takes 4096

// Chat is where a bot can write to.
type Chat struct {
	ID   string
	Name string
}

// telegramCall runs one method. The token is part of the address, so an
// error of the HTTP client, which quotes the address, is never passed on.
func telegramCall(ctx context.Context, h *http.Client, token, method string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPI+"/bot"+token+"/"+method, bytes.NewReader(b))
	if err != nil {
		return errors.New("token của bot không hợp lệ")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("không kết nối được tới Telegram: %w", err)
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return fmt.Errorf("Telegram trả lời không đọc được (HTTP %d)", resp.StatusCode)
	}
	if !r.OK {
		switch r.Code {
		case 401, 404:
			return errors.New("Telegram không nhận token này: sao chép lại từ @BotFather")
		case 403:
			return errors.New("bot chưa được phép nhắn tới nơi này: mở bot, bấm Start (hoặc thêm bot vào nhóm)")
		case 409:
			return errors.New("bot này đang được một phần mềm khác dùng: hãy tạo bot riêng cho panel")
		}
		return errors.New("Telegram từ chối: " + r.Description)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(r.Result, out)
}

// Telegram sends plain text to a chat.
func Telegram(ctx context.Context, h *http.Client, token, chat, text string) error {
	if utf8.RuneCountInString(text) > telegramMax {
		text = string([]rune(text)[:telegramMax]) + "…"
	}
	return telegramCall(ctx, h, token, "sendMessage", map[string]any{
		"chat_id": chat, "text": text, "link_preview_options": map[string]bool{"is_disabled": true}}, nil)
}

// TelegramChats lists the chats that wrote to the bot lately, the newest
// first, and the bot's own name.
func TelegramChats(ctx context.Context, h *http.Client, token string) ([]Chat, string, error) {
	var me struct {
		Username string `json:"username"`
	}
	if err := telegramCall(ctx, h, token, "getMe", map[string]any{}, &me); err != nil {
		return nil, "", err
	}
	type chat struct {
		ID       int64  `json:"id"`
		Title    string `json:"title"`
		First    string `json:"first_name"`
		Last     string `json:"last_name"`
		Username string `json:"username"`
	}
	type holder struct {
		Chat chat `json:"chat"`
	}
	var ups []struct {
		Message *holder `json:"message"`
		Channel *holder `json:"channel_post"`
		Member  *holder `json:"my_chat_member"`
	}
	if err := telegramCall(ctx, h, token, "getUpdates", map[string]any{"timeout": 0, "limit": 100}, &ups); err != nil {
		return nil, me.Username, err
	}
	seen := map[int64]bool{}
	out := []Chat{}
	for i := len(ups) - 1; i >= 0; i-- {
		for _, m := range []*holder{ups[i].Message, ups[i].Channel, ups[i].Member} {
			if m == nil || seen[m.Chat.ID] {
				continue
			}
			seen[m.Chat.ID] = true
			name := m.Chat.Title
			if name == "" {
				name = m.Chat.First
				if m.Chat.Last != "" {
					name += " " + m.Chat.Last
				}
			}
			if m.Chat.Username != "" {
				name += " (@" + m.Chat.Username + ")"
			}
			out = append(out, Chat{ID: strconv.FormatInt(m.Chat.ID, 10), Name: name})
		}
	}
	return out, me.Username, nil
}
