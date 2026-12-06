package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// asset is one embedded UI file, held in memory with a pre-gzipped copy so
// serving the UI costs no CPU per request.
type asset struct {
	ctype string
	raw   []byte
	gz    []byte // nil when compression does not help
}

type staticFiles struct {
	files map[string]*asset // keyed by clean path without leading slash
}

var compressible = map[string]bool{
	".html": true, ".js": true, ".css": true, ".svg": true, ".json": true, ".txt": true, ".map": true,
}

func loadStatic(fsys fs.FS) (*staticFiles, error) {
	s := &staticFiles{files: map[string]*asset{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(path.Base(p), ".") {
			return err
		}
		f, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(f)
		if err != nil {
			return err
		}
		ext := path.Ext(p)
		a := &asset{raw: raw, ctype: mime.TypeByExtension(ext)}
		switch ext { // the host's mime table may be missing or wrong
		case ".js", ".mjs":
			a.ctype = "text/javascript; charset=utf-8"
		case ".css":
			a.ctype = "text/css; charset=utf-8"
		case ".html":
			a.ctype = "text/html; charset=utf-8"
		case ".svg":
			a.ctype = "image/svg+xml"
		case ".json", ".map":
			a.ctype = "application/json"
		case ".woff2":
			a.ctype = "font/woff2"
		}
		if a.ctype == "" {
			a.ctype = "application/octet-stream"
		}
		if compressible[ext] && len(raw) > 1024 {
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			zw.Write(raw)
			zw.Close()
			if buf.Len() < len(raw) {
				a.gz = buf.Bytes()
			}
		}
		s.files[p] = a
		return nil
	})
	return s, err
}

const notBuilt = `<!doctype html><meta charset="utf-8"><title>VPanel</title>
<p style="font-family:sans-serif;margin:3rem">Giao diện chưa được build. Chạy <code>scripts/build.ps1</code>.</p>`

func (s *staticFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	a, ok := s.files[name]
	if !ok {
		// A path with an extension is a missing file; anything else is a
		// client-side route and gets the app shell.
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		if a, ok = s.files[name]; !ok {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			io.WriteString(w, notBuilt)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	if strings.HasPrefix(name, "assets/") {
		// Vite puts a content hash in these file names.
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-store")
	}
	body := a.raw
	if a.gz != nil {
		h.Add("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			body = a.gz
		}
	}
	h.Set("Content-Length", itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
