package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// EmailConf is an SMTP server and who writes to whom. Port 465 speaks TLS
// from the start; any other has to offer STARTTLS, except on this machine.
type EmailConf struct {
	Host       string
	Port       int
	User, Pass string
	From       string
	To         []string
}

// smtpRoots is replaced in tests (nil = the system's).
var smtpRoots *x509.CertPool

var reHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)

func plainAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && !strings.ContainsAny(s, "\r\n<> ") && len(s) <= 254
}

// CheckEmail checks everything but the password.
func CheckEmail(c EmailConf) error {
	if !reHost.MatchString(c.Host) {
		return errors.New("máy chủ SMTP không hợp lệ (ví dụ smtp.gmail.com)")
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("port SMTP không hợp lệ (thường là 587 hoặc 465)")
	}
	if len(c.User) > 254 || strings.ContainsAny(c.User, "\r\n\x00") {
		return errors.New("tài khoản gửi thư không hợp lệ")
	}
	if !plainAddress(c.From) {
		return errors.New("địa chỉ gửi không hợp lệ")
	}
	if len(c.To) == 0 || len(c.To) > 5 {
		return errors.New("nhập từ 1 đến 5 địa chỉ nhận")
	}
	for _, t := range c.To {
		if !plainAddress(t) {
			return fmt.Errorf("địa chỉ nhận không hợp lệ: %q", t)
		}
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Email sends plain text.
func Email(ctx context.Context, d *net.Dialer, c EmailConf, subject, text string) error {
	if err := CheckEmail(c); err != nil {
		return err
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
	if err != nil {
		return fmt.Errorf("không kết nối được tới %s:%d (nhiều nhà cung cấp VPS chặn port gửi thư): %w", c.Host, c.Port, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(45 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	_ = conn.SetDeadline(deadline)
	tc := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: smtpRoots}
	secure := c.Port == 465
	if secure {
		conn = tls.Client(conn, tc)
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return fmt.Errorf("máy chủ SMTP không trả lời đúng: %w", err)
	}
	defer cl.Close()
	if !secure {
		if ok, _ := cl.Extension("STARTTLS"); ok {
			if err := cl.StartTLS(tc); err != nil {
				return fmt.Errorf("không mã hóa được kết nối: %w", err)
			}
		} else if !isLoopback(c.Host) {
			return errors.New("máy chủ SMTP không hỗ trợ mã hóa (STARTTLS) ở port này: thử port 465 hoặc 587")
		}
	}
	if c.User != "" {
		if err := cl.Auth(pickAuth(cl, c)); err != nil {
			return fmt.Errorf("đăng nhập SMTP thất bại (Gmail cần mật khẩu ứng dụng, không phải mật khẩu thường): %w", err)
		}
	}
	if err := cl.Mail(c.From); err != nil {
		return fmt.Errorf("máy chủ không nhận địa chỉ gửi: %w", err)
	}
	for _, t := range c.To {
		if err := cl.Rcpt(t); err != nil {
			return fmt.Errorf("máy chủ không nhận địa chỉ %s: %w", t, err)
		}
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message(c, subject, text)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("máy chủ không nhận thư: %w", err)
	}
	_ = cl.Quit()
	return nil
}

func message(c EmailConf, subject, text string) []byte {
	var b bytes.Buffer
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	_, domain, _ := strings.Cut(c.From, "@")
	subject = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, subject)
	for _, h := range [][2]string{
		{"From", (&mail.Address{Name: "VPanel", Address: c.From}).String()},
		{"To", strings.Join(c.To, ", ")},
		{"Subject", mime.BEncoding.Encode("utf-8", subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "base64"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.Bytes()
}

// pickAuth prefers PLAIN; some servers only take LOGIN. Both are used over
// TLS (or on this machine) only.
func pickAuth(cl *smtp.Client, c EmailConf) smtp.Auth {
	_, methods := cl.Extension("AUTH")
	up := " " + strings.ToUpper(methods) + " "
	if !strings.Contains(up, " PLAIN ") && strings.Contains(up, " LOGIN ") {
		return &loginAuth{c}
	}
	return smtp.PlainAuth("", c.User, c.Pass, c.Host)
}

type loginAuth struct{ c EmailConf }

func (l *loginAuth) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS && !isLoopback(s.Name) {
		return "", nil, errors.New("kết nối không được mã hóa")
	}
	return "LOGIN", nil, nil
}

func (l *loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch q := strings.ToLower(string(from)); {
	case strings.HasPrefix(q, "user"):
		return []byte(l.c.User), nil
	case strings.HasPrefix(q, "pass"):
		return []byte(l.c.Pass), nil
	}
	return nil, errors.New("máy chủ hỏi điều không hiểu được")
}
