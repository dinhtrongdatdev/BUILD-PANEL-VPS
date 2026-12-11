package remote

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The GET Object example from the AWS Signature Version 4 documentation.
func TestSignAWSExample(t *testing.T) {
	c := S3Config{Region: "us-east-1", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	r, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	r.Header.Set("Range", "bytes=0-9")
	sign(r, c, emptySHA256, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := r.Header.Get("Authorization"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// fakeS3 keeps objects in memory and speaks enough of the S3 API.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	uploads map[string]map[int][]byte
	parts   int
	fail    int // fail this many PUTs with 500 first
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/") {
		http.Error(w, "<Error><Code>AccessDenied</Code><Message>no</Message></Error>", http.StatusForbidden)
		return
	}
	// path style: /bucket/key
	key := strings.TrimPrefix(r.URL.Path, "/bkt")
	key = strings.TrimPrefix(key, "/")
	q := r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == http.MethodPut && f.fail > 0:
		f.fail--
		http.Error(w, "busy", http.StatusServiceUnavailable)
	case r.Method == http.MethodPost && q.Has("uploads"):
		f.uploads["u1"] = map[int][]byte{}
		fmt.Fprint(w, "<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>")
	case r.Method == http.MethodPut && q.Get("uploadId") != "":
		var n int
		fmt.Sscan(q.Get("partNumber"), &n)
		f.uploads[q.Get("uploadId")][n] = body
		f.parts++
		w.Header().Set("ETag", fmt.Sprintf(`"etag%d"`, n))
	case r.Method == http.MethodPost && q.Get("uploadId") != "":
		var cu completeUpload
		xml.Unmarshal(body, &cu)
		var all []byte
		for _, p := range cu.Parts {
			all = append(all, f.uploads[q.Get("uploadId")][p.PartNumber]...)
		}
		f.objects[key] = all
		fmt.Fprint(w, "<CompleteMultipartUploadResult/>")
	case r.Method == http.MethodPut:
		f.objects[key] = body
	case r.Method == http.MethodGet && q.Get("list-type") == "2":
		names := []string{}
		for k := range f.objects {
			if strings.HasPrefix(k, q.Get("prefix")) {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		fmt.Fprint(w, "<ListBucketResult>")
		for _, k := range names {
			fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-12-11T00:00:00.000Z</LastModified></Contents>", k, len(f.objects[k]))
		}
		fmt.Fprint(w, "<IsTruncated>false</IsTruncated></ListBucketResult>")
	case r.Method == http.MethodGet:
		b, ok := f.objects[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
			return
		}
		w.Write(b)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func tempFile(t *testing.T, content string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(content)
	t.Cleanup(func() { f.Close() })
	return f
}

func TestS3Store(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}, uploads: map[string]map[int][]byte{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	s, err := NewS3(S3Config{Endpoint: srv.URL, Bucket: "bkt", Prefix: "/vps1/", AccessKey: "AK", SecretKey: "SK", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := Test(ctx, s); err != nil {
		t.Fatal(err)
	}

	// small: one PUT, survives a 503 on the way
	fake.fail = 1
	if err := s.Put(ctx, "a.sql.gz", tempFile(t, "hello"), 5); err != nil {
		t.Fatal(err)
	}
	if string(fake.objects["vps1/a.sql.gz"]) != "hello" {
		t.Fatalf("%q", fake.objects)
	}

	// large: in parts
	singleMax, partSize = 10, 4
	defer func() { singleMax, partSize = 64<<20, 32<<20 }()
	big := strings.Repeat("0123456789", 3) // 30 bytes -> 8 parts
	if err := s.Put(ctx, "b.tar.gz", tempFile(t, big), int64(len(big))); err != nil {
		t.Fatal(err)
	}
	if string(fake.objects["vps1/b.tar.gz"]) != big || fake.parts != 8 {
		t.Fatalf("parts=%d %q", fake.parts, fake.objects["vps1/b.tar.gz"])
	}

	objs, err := s.List(ctx)
	if err != nil || len(objs) != 2 || objs[0].Name != "a.sql.gz" || objs[1].Size != 30 {
		t.Fatalf("%+v %v", objs, err)
	}
	var sb strings.Builder
	if err := s.Get(ctx, "b.tar.gz", &sb); err != nil || sb.String() != big {
		t.Fatalf("%q %v", sb.String(), err)
	}
	if err := s.Delete(ctx, "a.sql.gz"); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.objects["vps1/a.sql.gz"]; ok {
		t.Fatal("not deleted")
	}

	bad, _ := NewS3(S3Config{Endpoint: srv.URL, Bucket: "bkt", AccessKey: "XX", SecretKey: "SK", PathStyle: true})
	if err := Test(ctx, bad); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestS3URLs(t *testing.T) {
	s, _ := NewS3(S3Config{Endpoint: "https://s3.ap-southeast-1.amazonaws.com", Bucket: "b", Prefix: "x", AccessKey: "a", SecretKey: "s"})
	u := s.(*s3Store).objectURL("x/a b+c.tar.gz", url.Values{"partNumber": {"1"}, "uploadId": {"a/b"}})
	if u.String() != "https://b.s3.ap-southeast-1.amazonaws.com/x/a%20b%2Bc.tar.gz?partNumber=1&uploadId=a%2Fb" {
		t.Fatal(u.String())
	}
	for _, e := range []string{"s3.amazonaws.com", "ftp://x", "https://x/path"} {
		if _, err := NewS3(S3Config{Endpoint: e, Bucket: "b", AccessKey: "a", SecretKey: "s"}); err == nil {
			t.Errorf("%s accepted", e)
		}
	}
}
