package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

const (
	hdrTicket   = "X-Vp-Ticket"
	hdrClientIP = "X-Vp-Client-Ip"
	hdrUA       = "X-Vp-Ua"
	hdrName     = "X-Vp-Name"
	hdrAPIKey   = "X-Vp-Apikey"
)

// InvokeDownload calls a download method. On success the caller must close
// the returned body; size is -1 when unknown.
func (c *Client) InvokeDownload(ctx context.Context, method string, m Meta, params url.Values) (body io.ReadCloser, name string, size int64, err error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://core/rpc/"+method+"?"+params.Encode(), http.NoBody)
	if err != nil {
		return nil, "", 0, err
	}
	if m.Ticket != "" {
		hr.Header.Set(hdrTicket, m.Ticket)
	}
	hr.Header.Set(hdrClientIP, m.ClientIP)
	hr.Header.Set(hdrUA, m.UserAgent)
	res, err := c.hc.Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", 0, ctx.Err()
		}
		return nil, "", 0, ErrUnavailable
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		var eb ErrorBody
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		if json.Unmarshal(data, &eb) != nil || eb.Error == nil {
			return nil, "", 0, ErrInternal
		}
		eb.Error.Status = res.StatusCode
		return nil, "", 0, eb.Error
	}
	name, _ = url.PathUnescape(res.Header.Get(hdrName))
	return res.Body, name, res.ContentLength, nil
}

// Client calls the core over its unix socket.
type Client struct {
	hc   *http.Client
	dial func(ctx context.Context) (net.Conn, error)
}

func NewClient(socket string) *Client {
	return NewClientDial(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	})
}

// NewClientDial builds a client over an arbitrary connection factory.
func NewClientDial(dial func(ctx context.Context) (net.Conn, error)) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		// Connections to the core are kept open and reused. The pool is sized
		// for a burst of concurrent requests so they do not each pay for a
		// new connection; idle ones cost a few kilobytes and are dropped
		// after a minute.
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     time.Minute,
		DisableCompression:  true,
	}
	return &Client{hc: &http.Client{Transport: tr}, dial: dial}
}

// maxReply bounds what the web tier will buffer from the core.
const maxReply = 32 << 20

// roundTrip sends one JSON call and returns the raw JSON reply.
func (c *Client) roundTrip(ctx context.Context, method string, m Meta, body []byte) ([]byte, error) {
	return c.send(ctx, "http://core/rpc/"+method, "application/json", m, bytes.NewReader(body), int64(len(body)))
}

// InvokeStream calls a raw-body method: body is streamed to the core as is
// (size is its length, or -1 if unknown) and params travel in the query.
func (c *Client) InvokeStream(ctx context.Context, method string, m Meta, params url.Values, body io.Reader, size int64) ([]byte, error) {
	return c.send(ctx, "http://core/rpc/"+method+"?"+params.Encode(), "application/octet-stream", m, body, size)
}

// send performs one call. Errors returned by the core come back as *Error;
// transport failures become ErrUnavailable.
func (c *Client) send(ctx context.Context, target, contentType string, m Meta, body io.Reader, size int64) ([]byte, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return nil, err
	}
	if size >= 0 {
		hr.ContentLength = size
	}
	hr.Header.Set("Content-Type", contentType)
	if m.Ticket != "" {
		hr.Header.Set(hdrTicket, m.Ticket)
	}
	if m.APIKey != "" {
		hr.Header.Set(hdrAPIKey, m.APIKey)
	}
	hr.Header.Set(hdrClientIP, m.ClientIP)
	hr.Header.Set(hdrUA, m.UserAgent)

	res, err := c.hc.Do(hr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxReply))
	if err != nil {
		return nil, ErrUnavailable
	}
	if res.StatusCode != http.StatusOK {
		var eb ErrorBody
		if json.Unmarshal(data, &eb) != nil || eb.Error == nil {
			return nil, ErrInternal
		}
		eb.Error.Status = res.StatusCode
		return nil, eb.Error
	}
	return data, nil
}

// Invoke calls method with req and decodes the reply into Resp. Use it when
// the caller needs to look inside the reply.
func Invoke[Req, Resp any](ctx context.Context, c *Client, method string, m Meta, req *Req) (*Resp, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	data, err := c.roundTrip(ctx, method, m, body)
	if err != nil {
		return nil, err
	}
	out := new(Resp)
	if err := json.Unmarshal(data, out); err != nil {
		return nil, errors.New("rpc: malformed response from core")
	}
	return out, nil
}

// InvokeRaw calls method with req and returns the core's JSON reply as is.
// The web tier uses it for replies it only relays to the browser, which
// saves decoding and re-encoding every response.
func InvokeRaw[Req any](ctx context.Context, c *Client, method string, m Meta, req *Req) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return c.roundTrip(ctx, method, m, body)
}
