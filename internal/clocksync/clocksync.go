// Package clocksync asks other machines what time it is: an NTP server
// over IPv4 (to find out whether NTP gets through at all), and, where UDP
// port 123 is blocked, well-known HTTPS sites through the Date header of
// their answer. It only measures; the core decides what to do.
package clocksync

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"time"
)

// NTPServers are asked over IPv4.
var NTPServers = []string{"ntp.ubuntu.com", "time.google.com", "time.cloudflare.com", "pool.ntp.org"}

// HTTPSSites answer with a Date header; certificates are verified, so a
// man in the middle cannot move the clock.
var HTTPSSites = []string{"https://www.google.com/", "https://www.cloudflare.com/", "https://github.com/"}

// ntpEpoch is 1900-01-01 in Unix seconds (negative).
const ntpEpoch = -2208988800

// NTPAnswering returns the IPv4 addresses of the servers that answer an
// NTP query, at most max of them.
func NTPAnswering(ctx context.Context, servers []string, max int) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range servers {
		ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", s)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			a := ip.String()
			if seen[a] {
				continue
			}
			seen[a] = true
			if _, err := NTPQuery(ctx, a); err == nil {
				out = append(out, a)
				break // one address per server name is enough
			}
		}
		if len(out) >= max {
			break
		}
	}
	return out
}

// NTPQuery sends one SNTP request to an IPv4 address and returns how far
// the local clock is behind the server's.
func NTPQuery(ctx context.Context, addr string) (time.Duration, error) {
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "udp4", net.JoinHostPort(addr, "123"))
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	req := make([]byte, 48)
	req[0] = 0x23 // version 4, client
	t1 := time.Now()
	if _, err := conn.Write(req); err != nil {
		return 0, err
	}
	resp := make([]byte, 48)
	n, err := conn.Read(resp)
	t4 := time.Now()
	if err != nil {
		return 0, err
	}
	if n < 48 || resp[0]&0x7 != 4 || resp[1] == 0 {
		return 0, errors.New("câu trả lời NTP không hợp lệ")
	}
	t2, t3 := ntpTime(resp[32:40]), ntpTime(resp[40:48])
	return (t2.Sub(t1) + t3.Sub(t4)) / 2, nil
}

func ntpTime(b []byte) time.Time {
	sec := int64(binary.BigEndian.Uint32(b[0:4]))
	frac := int64(binary.BigEndian.Uint32(b[4:8]))
	return time.Unix(sec+ntpEpoch, frac*1e9>>32)
}

// DateOffset is how far the local clock is behind a server whose Date
// header (whole seconds) arrived in an answer to a request sent at sent and
// received at recv: the server's clock read somewhere in that second, so
// its middle is the best guess, at the midpoint of the round trip.
func DateOffset(sent, recv, date time.Time) time.Duration {
	mid := sent.Add(recv.Sub(sent) / 2)
	return date.Add(500 * time.Millisecond).Sub(mid)
}

// HTTPSOffset asks each site and returns the median offset; at least two
// must answer and agree within two seconds.
func HTTPSOffset(ctx context.Context, sites []string) (time.Duration, error) {
	hc := &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var offs []time.Duration
	var lastErr error
	for _, u := range sites {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("User-Agent", "vpanel-clock")
		sent := time.Now()
		resp, err := hc.Do(req)
		recv := time.Now()
		if err != nil {
			lastErr = err
			continue
		}
		resp.Body.Close()
		date, err := http.ParseTime(resp.Header.Get("Date"))
		if err != nil || recv.Sub(sent) > 5*time.Second {
			lastErr = fmt.Errorf("%s: không đọc được giờ", u)
			continue
		}
		offs = append(offs, DateOffset(sent, recv, date))
	}
	if len(offs) < 2 {
		if lastErr == nil {
			lastErr = errors.New("không đủ trang trả lời")
		}
		return 0, fmt.Errorf("không lấy được giờ chuẩn qua HTTPS: %w", lastErr)
	}
	return Agree(offs)
}

// Agree returns the median of the offsets, provided the two closest to it
// are within two seconds of each other.
func Agree(offs []time.Duration) (time.Duration, error) {
	s := append([]time.Duration(nil), offs...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	m := s[len(s)/2]
	near := 0
	for _, o := range s {
		if d := o - m; d > -2*time.Second && d < 2*time.Second {
			near++
		}
	}
	if near < 2 {
		return 0, errors.New("các trang báo giờ khác nhau quá nhiều")
	}
	return m, nil
}
