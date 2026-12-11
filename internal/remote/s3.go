package remote

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3Config reaches a bucket on AWS S3 or a compatible service (Cloudflare
// R2, Backblaze B2, MinIO, Wasabi…).
type S3Config struct {
	// Endpoint is the service's base URL, e.g. https://s3.ap-southeast-1.amazonaws.com
	// or https://<account>.r2.cloudflarestorage.com.
	Endpoint  string
	Region    string
	Bucket    string
	Prefix    string // folder inside the bucket, without slashes at the ends
	AccessKey string
	SecretKey string
	// PathStyle puts the bucket in the path (MinIO and most self-hosted
	// services) instead of the host name.
	PathStyle bool
}

const (
	emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	unsigned    = "UNSIGNED-PAYLOAD"
	retries     = 3
)

// Files up to singleMax go in one request; larger ones in parts of
// partSize, read straight from the file (no buffering in memory). Tests
// lower them.
var (
	singleMax int64 = 64 << 20
	partSize  int64 = 32 << 20
)

type s3Store struct {
	c    S3Config
	base *url.URL
	hc   *http.Client
	now  func() time.Time
}

// NewS3 checks the configuration and returns the store.
func NewS3(c S3Config) (Store, error) {
	c.Prefix = strings.Trim(c.Prefix, "/")
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	u, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
		return nil, errors.New("endpoint phải có dạng https://tên-máy-chủ")
	}
	if c.Bucket == "" || c.AccessKey == "" || c.SecretKey == "" {
		return nil, errors.New("thiếu bucket, access key hoặc secret key")
	}
	return &s3Store{c: c, base: u, hc: &http.Client{Timeout: 0}, now: time.Now}, nil
}

func (s *s3Store) Close() error { return nil }

// objectURL is the URL of key (escaped per segment), with query q.
func (s *s3Store) objectURL(key string, q url.Values) *url.URL {
	u := *s.base
	segs := []string{}
	if s.c.PathStyle {
		segs = append(segs, s.c.Bucket)
	} else {
		u.Host = s.c.Bucket + "." + u.Host
	}
	if key != "" {
		segs = append(segs, strings.Split(key, "/")...)
	}
	esc := make([]string, len(segs))
	for i, p := range segs {
		esc[i] = uriEncode(p, true)
	}
	u.Path = "/" + strings.Join(segs, "/")
	u.RawPath = "/" + strings.Join(esc, "/")
	u.RawQuery = canonicalQuery(q)
	return &u
}

func (s *s3Store) key(name string) string {
	if s.c.Prefix == "" {
		return name
	}
	return s.c.Prefix + "/" + name
}

// uriEncode encodes per AWS rules: unreserved characters stay, everything
// else is %XX; a slash stays only when keepSlash.
func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func canonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, uriEncode(k, false)+"="+uriEncode(v, false))
		}
	}
	return strings.Join(parts, "&")
}

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// sign adds the AWS Signature Version 4 headers to r. payload is the hex
// SHA-256 of the body, or UNSIGNED-PAYLOAD.
func sign(r *http.Request, c S3Config, payload string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	r.Header.Set("x-amz-date", amzDate)
	r.Header.Set("x-amz-content-sha256", payload)
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}

	// Signed: host, and every x-amz-*, range and content-type header.
	hdr := map[string]string{"host": host}
	for k, v := range r.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-") || lk == "range" || lk == "content-type" || lk == "content-md5" {
			hdr[lk] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
		}
	}
	names := make([]string, 0, len(hdr))
	for k := range hdr {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k + ":" + hdr[k] + "\n")
	}
	signed := strings.Join(names, ";")
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	creq := strings.Join([]string{r.Method, path, r.URL.RawQuery, ch.String(), signed, payload}, "\n")
	sum := sha256.Sum256([]byte(creq))
	scope := day + "/" + c.Region + "/s3/aws4_request"
	sts := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	k := hmacSHA256([]byte("AWS4"+c.SecretKey), day)
	k = hmacSHA256(k, c.Region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, sts))
	r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+
		", SignedHeaders="+signed+", Signature="+sig)
}

type s3Error struct {
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

// do sends one request, retrying network errors and 5xx answers. body
// makes a fresh body for each attempt (nil: none).
func (s *s3Store) do(ctx context.Context, method string, u *url.URL, body func() (io.Reader, int64), payload string, okStatus ...int) (*http.Response, error) {
	var last error
	for attempt := 0; attempt < retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * 2 * time.Second):
			}
		}
		var rd io.Reader
		var n int64
		if body != nil {
			rd, n = body()
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
		if err != nil {
			return nil, err
		}
		req.URL = u
		if body != nil {
			req.ContentLength = n
		}
		sign(req, s.c, payload, s.now())
		resp, err := s.hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			last = fmt.Errorf("không kết nối được S3: %v", err)
			continue
		}
		for _, st := range okStatus {
			if resp.StatusCode == st {
				return resp, nil
			}
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		var e s3Error
		_ = xml.Unmarshal(raw, &e)
		msg := resp.Status
		if e.Code != "" {
			msg = e.Code
			if e.Message != "" {
				msg += ": " + e.Message
			}
		}
		last = fmt.Errorf("S3 trả về %s", msg)
		if resp.StatusCode < 500 {
			return nil, last
		}
	}
	return nil, last
}

func (s *s3Store) Put(ctx context.Context, name string, f *os.File, size int64) error {
	if size <= singleMax {
		resp, err := s.do(ctx, http.MethodPut, s.objectURL(s.key(name), nil), func() (io.Reader, int64) {
			return io.NewSectionReader(f, 0, size), size
		}, unsigned, http.StatusOK)
		if err != nil {
			return err
		}
		resp.Body.Close()
		return nil
	}
	return s.putMultipart(ctx, name, f, size)
}

type initResult struct {
	UploadID string `xml:"UploadId"`
}

type completePart struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

type completeUpload struct {
	XMLName xml.Name       `xml:"CompleteMultipartUpload"`
	Parts   []completePart `xml:"Part"`
}

func (s *s3Store) putMultipart(ctx context.Context, name string, f *os.File, size int64) error {
	key := s.key(name)
	resp, err := s.do(ctx, http.MethodPost, s.objectURL(key, url.Values{"uploads": {""}}), nil, emptySHA256, http.StatusOK)
	if err != nil {
		return err
	}
	var ir initResult
	err = xml.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&ir)
	resp.Body.Close()
	if err != nil || ir.UploadID == "" {
		return errors.New("S3 không mở được phiên tải lên nhiều phần")
	}
	abort := func() {
		actx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if r, err := s.do(actx, http.MethodDelete, s.objectURL(key, url.Values{"uploadId": {ir.UploadID}}), nil, emptySHA256, http.StatusNoContent, http.StatusOK); err == nil {
			r.Body.Close()
		}
	}
	var done completeUpload
	for off, n := int64(0), 1; off < size; off, n = off+partSize, n+1 {
		ln := min(partSize, size-off)
		q := url.Values{"partNumber": {strconv.Itoa(n)}, "uploadId": {ir.UploadID}}
		start := off
		resp, err := s.do(ctx, http.MethodPut, s.objectURL(key, q), func() (io.Reader, int64) {
			return io.NewSectionReader(f, start, ln), ln
		}, unsigned, http.StatusOK)
		if err != nil {
			abort()
			return fmt.Errorf("phần %d: %w", n, err)
		}
		etag := resp.Header.Get("ETag")
		resp.Body.Close()
		if etag == "" {
			abort()
			return fmt.Errorf("phần %d: S3 không trả về ETag", n)
		}
		done.Parts = append(done.Parts, completePart{PartNumber: n, ETag: etag})
	}
	body, _ := xml.Marshal(done)
	sum := sha256.Sum256(body)
	resp, err = s.do(ctx, http.MethodPost, s.objectURL(key, url.Values{"uploadId": {ir.UploadID}}), func() (io.Reader, int64) {
		return bytes.NewReader(body), int64(len(body))
	}, hex.EncodeToString(sum[:]), http.StatusOK)
	if err != nil {
		abort()
		return err
	}
	// A 200 can still carry an error in its body.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if bytes.Contains(raw, []byte("<Error>")) {
		var e s3Error
		_ = xml.Unmarshal(raw, &e)
		abort()
		return fmt.Errorf("S3 không ghép được các phần: %s %s", e.Code, e.Message)
	}
	return nil
}

func (s *s3Store) Get(ctx context.Context, name string, w io.Writer) error {
	resp, err := s.do(ctx, http.MethodGet, s.objectURL(s.key(name), nil), nil, emptySHA256, http.StatusOK)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	return err
}

func (s *s3Store) Delete(ctx context.Context, name string) error {
	resp, err := s.do(ctx, http.MethodDelete, s.objectURL(s.key(name), nil), nil, emptySHA256, http.StatusNoContent, http.StatusOK)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

type listResult struct {
	Contents []struct {
		Key          string    `xml:"Key"`
		Size         int64     `xml:"Size"`
		LastModified time.Time `xml:"LastModified"`
	} `xml:"Contents"`
	IsTruncated bool   `xml:"IsTruncated"`
	NextToken   string `xml:"NextContinuationToken"`
}

func (s *s3Store) List(ctx context.Context) ([]Object, error) {
	prefix := ""
	if s.c.Prefix != "" {
		prefix = s.c.Prefix + "/"
	}
	out := []Object{}
	token := ""
	for page := 0; page < 1000; page++ {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "delimiter": {"/"}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.do(ctx, http.MethodGet, s.objectURL("", q), nil, emptySHA256, http.StatusOK)
		if err != nil {
			return nil, err
		}
		var lr listResult
		err = xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&lr)
		resp.Body.Close()
		if err != nil {
			return nil, errors.New("không đọc được danh sách file từ S3")
		}
		for _, c := range lr.Contents {
			out = append(out, Object{Name: strings.TrimPrefix(c.Key, prefix), Size: c.Size, Time: c.LastModified})
		}
		if !lr.IsTruncated || lr.NextToken == "" {
			return out, nil
		}
		token = lr.NextToken
	}
	return out, nil
}
