package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const token = "123456789:AAE-secret-secret-secret-secret"

func TestTelegram(t *testing.T) {
	var body string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		switch {
		case !strings.HasPrefix(r.URL.Path, "/bot"+token+"/"):
			w.WriteHeader(401)
			io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			io.WriteString(w, `{"ok":true,"result":{}}`)
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			io.WriteString(w, `{"ok":true,"result":{"username":"my_bot"}}`)
		default:
			io.WriteString(w, `{"ok":true,"result":[
				{"message":{"chat":{"id":7,"first_name":"An","username":"an"}}},
				{"message":{"chat":{"id":7,"first_name":"An","username":"an"}}},
				{"my_chat_member":{"chat":{"id":-1001,"title":"Nhóm web"}}}]}`)
		}
	}))
	defer ts.Close()
	old := telegramAPI
	t.Cleanup(func() { telegramAPI = old })
	telegramAPI = ts.URL
	ctx := context.Background()

	if err := Telegram(ctx, ts.Client(), token, "7", "xin chào"); err != nil || !strings.Contains(body, "xin chào") || !strings.Contains(body, `"chat_id":"7"`) {
		t.Fatalf("send: %v %s", err, body)
	}
	if err := Telegram(ctx, ts.Client(), token, "7", strings.Repeat("ệ", 9000)); err != nil || strings.Count(body, "ệ") != telegramMax {
		t.Fatalf("a long message is cut: %v", err)
	}
	if err := Telegram(ctx, ts.Client(), "1:bad", "7", "x"); err == nil || !strings.Contains(err.Error(), "BotFather") {
		t.Fatalf("bad token: %v", err)
	}
	chats, bot, err := TelegramChats(ctx, ts.Client(), token)
	if err != nil || bot != "my_bot" || len(chats) != 2 || chats[0] != (Chat{"-1001", "Nhóm web"}) || chats[1] != (Chat{"7", "An (@an)"}) {
		t.Fatalf("chats: %v %q %v", chats, bot, err)
	}
	// The address holds the token: it must not be in what is said about a failure.
	ts.Close()
	if err := Telegram(ctx, http.DefaultClient, token, "7", "x"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error shows the token: %v", err)
	}
}

// smtpServer takes one connection and returns what it was told.
func smtpServer(t *testing.T, tc *tls.Config, startTLS bool) (int, chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		var log strings.Builder
		defer func() { got <- log.String() }()
		r := bufio.NewReader(conn)
		say := func(s string) { io.WriteString(conn, s+"\r\n") }
		say("220 test")
		secure, data := false, false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			log.WriteString(line + "\n")
			switch up := strings.ToUpper(line); {
			case data:
				if line == "." {
					data = false
					say("250 ok")
				}
			case strings.HasPrefix(up, "EHLO"):
				if startTLS && !secure {
					say("250-test\r\n250 STARTTLS")
				} else {
					say("250-test\r\n250 AUTH LOGIN")
				}
			case up == "STARTTLS":
				say("220 go")
				conn = tls.Server(conn, tc)
				r, secure = bufio.NewReader(conn), true
			case up == "AUTH LOGIN":
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				u, _ := r.ReadString('\n')
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				p, _ := r.ReadString('\n')
				ub, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(u))
				pb, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(p))
				log.WriteString("LOGIN " + string(ub) + "/" + string(pb) + "\n")
				say("235 ok")
			case up == "DATA":
				data = true
				say("354 go")
			case up == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, got
}

func TestEmail(t *testing.T) {
	ts := httptest.NewTLSServer(nil)
	defer ts.Close()
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	old := smtpRoots
	t.Cleanup(func() { smtpRoots = old })
	smtpRoots = pool

	port, got := smtpServer(t, &tls.Config{Certificates: ts.TLS.Certificates}, true)
	c := EmailConf{Host: "127.0.0.1", Port: port, User: "me@example.com", Pass: "pw", From: "me@example.com", To: []string{"a@example.com", "b@example.com"}}
	if err := Email(context.Background(), &net.Dialer{}, c, "Sự cố\r\nBcc: x@example.com", "Dòng một\nDòng hai"); err != nil {
		t.Fatal(err)
	}
	s := <-got
	for _, want := range []string{"STARTTLS", "LOGIN me@example.com/pw", "MAIL FROM:<me@example.com>", "RCPT TO:<b@example.com>", "To: a@example.com, b@example.com",
		base64.StdEncoding.EncodeToString([]byte("Dòng một\nDòng hai"))} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "\nBcc:") {
		t.Fatalf("header injected:\n%s", s)
	}

	// A certificate nobody vouches for is refused before the password is sent.
	smtpRoots = x509.NewCertPool()
	c.Port, got = smtpServer(t, &tls.Config{Certificates: ts.TLS.Certificates}, true)
	if err := Email(context.Background(), &net.Dialer{}, c, "x", "y"); err == nil {
		t.Fatal("unknown certificate accepted")
	}
	if s := <-got; strings.Contains(s, "LOGIN") {
		t.Fatalf("password sent:\n%s", s)
	}
}

func TestCheckEmail(t *testing.T) {
	ok := EmailConf{Host: "smtp.example.com", Port: 587, From: "a@example.com", To: []string{"b@example.com"}}
	if err := CheckEmail(ok); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func(*EmailConf){
		func(c *EmailConf) { c.Host = "smtp example" },
		func(c *EmailConf) { c.Port = 0 },
		func(c *EmailConf) { c.From = "a@example.com\r\nX: y" },
		func(c *EmailConf) { c.To = nil },
		func(c *EmailConf) { c.To = []string{"B <b@example.com>"} },
	} {
		c := ok
		f(&c)
		if CheckEmail(c) == nil {
			t.Fatalf("accepted: %+v", c)
		}
	}
}
