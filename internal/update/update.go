// Package update finds, checks and installs new releases of the panel
// itself. Releases come from the project's GitHub repository, the same place
// the installer takes them from, and every file is checked against the
// release's SHA256SUMS before it is used.
//
// Installing has two halves. The core downloads and checks the new binary,
// puts it in place and keeps the running one as vpanel.prev. The rest runs
// outside the core (whose restart it causes) as a transient systemd unit:
// the previous, known-good binary runs `vpanel update-finish`, which runs the
// new binary's setup, waits for both services to be up and stable, and puts
// the previous binary back if they are not.
package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repo is where releases are published.
const Repo = "dinhtrongdatdev/BUILD-PANEL-VPS"

const (
	// BinPath is the installed binary; PrevPath the one it replaced.
	BinPath  = "/usr/local/bin/vpanel"
	PrevPath = "/usr/local/bin/vpanel.prev"
	// Dir holds downloads, the database copy taken before an update, the
	// log of the last update and its result.
	Dir = "/var/lib/vpanel/update"
	// MaxBinary bounds a download.
	MaxBinary = 128 << 20
)

// ResultPath is where update-finish leaves the outcome for the new core.
func ResultPath() string { return filepath.Join(Dir, "last.json") }

// LogPath is the log of the last update.
func LogPath() string { return filepath.Join(Dir, "update.log") }

// ---- versions ----

// Version is a release number. Pre is a pre-release suffix ("rc1", "it").
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

var reVersion = regexp.MustCompile(`^v?([0-9]{1,4})\.([0-9]{1,4})\.([0-9]{1,4})(?:-([A-Za-z0-9.]{1,20}))?$`)

// Parse reads "v1.2.3", "1.2.3" or "1.2.3-rc1".
func Parse(s string) (Version, bool) {
	m := reVersion.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return Version{a, b, c, m[4]}, true
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Tag is the release tag of v.
func (v Version) Tag() string { return "v" + v.String() }

// Newer reports whether a is a later release than b. A release is later
// than its own pre-releases.
func Newer(a, b Version) bool {
	if a.Major != b.Major {
		return a.Major > b.Major
	}
	if a.Minor != b.Minor {
		return a.Minor > b.Minor
	}
	if a.Patch != b.Patch {
		return a.Patch > b.Patch
	}
	switch {
	case a.Pre == b.Pre:
		return false
	case a.Pre == "":
		return true
	case b.Pre == "":
		return false
	}
	return a.Pre > b.Pre
}

// AssetName is the release file for an architecture.
func AssetName(goarch string) string { return "vpanel-linux-" + goarch }

// ---- where releases come from ----

// Source finds and fetches releases.
type Source interface {
	// Latest returns the tag of the newest release.
	Latest(ctx context.Context) (string, error)
	// Fetch returns one file of a release, at most max bytes.
	Fetch(ctx context.Context, tag, name string, max int64) ([]byte, error)
	// Page is the release's page for people ("" if none).
	Page(tag string) string
	// Name says where releases come from.
	Name() string
}

// GitHub reads releases from github.com. It uses the release URLs (the same
// ones the installer uses), not the API, which has a low limit for clients
// without a token.
type GitHub struct {
	Repo      string
	UserAgent string
	Client    *http.Client
}

func (g GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func (g GitHub) Name() string { return "github.com/" + g.Repo }

func (g GitHub) Page(tag string) string {
	return "https://github.com/" + g.Repo + "/releases/tag/" + url.PathEscape(tag)
}

// Latest follows nothing: github.com answers /releases/latest with a
// redirect to /releases/tag/<tag>, and the tag is read from it.
func (g GitHub) Latest(ctx context.Context) (string, error) {
	c := *g.client()
	c.Timeout = 30 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://github.com/"+g.Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", g.UserAgent)
	res, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("không kết nối được github.com: %w", err)
	}
	res.Body.Close()
	loc := res.Header.Get("Location")
	if res.StatusCode/100 != 3 || loc == "" {
		return "", fmt.Errorf("github.com trả về %s, không thấy bản phát hành mới nhất", res.Status)
	}
	i := strings.LastIndex(loc, "/releases/tag/")
	if i < 0 {
		return "", fmt.Errorf("địa chỉ chuyển hướng lạ: %q", loc)
	}
	tag, err := url.PathUnescape(loc[i+len("/releases/tag/"):])
	if err != nil {
		return "", err
	}
	if _, ok := Parse(tag); !ok {
		return "", fmt.Errorf("tên bản phát hành không hợp lệ: %q", tag)
	}
	return tag, nil
}

func (g GitHub) Fetch(ctx context.Context, tag, name string, max int64) ([]byte, error) {
	if _, ok := Parse(tag); !ok {
		return nil, fmt.Errorf("tên bản phát hành không hợp lệ: %q", tag)
	}
	u := "https://github.com/" + g.Repo + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", g.UserAgent)
	res, err := g.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("tải %s: %w", name, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tải %s: %s", name, res.Status)
	}
	return readMax(res.Body, max, name)
}

// Dir reads releases from a local folder laid out as <path>/latest (a file
// holding the tag) and <path>/<tag>/<file>. Only for tests: the core uses it
// when VPANEL_UPDATE_DIR is set in its environment, which only root can do.
type DirSource struct{ Path string }

func (d DirSource) Name() string       { return d.Path }
func (d DirSource) Page(string) string { return "" }

func (d DirSource) Latest(context.Context) (string, error) {
	b, err := os.ReadFile(filepath.Join(d.Path, "latest"))
	if err != nil {
		return "", err
	}
	tag := strings.TrimSpace(string(b))
	if _, ok := Parse(tag); !ok {
		return "", fmt.Errorf("tên bản phát hành không hợp lệ: %q", tag)
	}
	return tag, nil
}

func (d DirSource) Fetch(_ context.Context, tag, name string, max int64) ([]byte, error) {
	if _, ok := Parse(tag); !ok || strings.ContainsAny(name, `/\`) {
		return nil, errors.New("tên không hợp lệ")
	}
	f, err := os.Open(filepath.Join(d.Path, tag, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readMax(f, max, name)
}

// SourceFromEnv is GitHub, unless the test override is set.
func SourceFromEnv(userAgent string) Source {
	if p := os.Getenv("VPANEL_UPDATE_DIR"); p != "" && filepath.IsAbs(p) {
		return DirSource{Path: p}
	}
	return GitHub{Repo: Repo, UserAgent: userAgent}
}

func readMax(r io.Reader, max int64, name string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, fmt.Errorf("tải %s: %w", name, err)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s lớn bất thường (> %d MB)", name, max>>20)
	}
	return b, nil
}

// ---- checking ----

// Verify checks data against its line in a SHA256SUMS file ("<hex>  name"
// or "<hex> *name", as sha256sum writes).
func Verify(sums []byte, name string, data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 || strings.TrimPrefix(f[1], "*") != name {
			continue
		}
		want, err := hex.DecodeString(f[0])
		if err != nil || len(want) != sha256.Size {
			return fmt.Errorf("dòng SHA256SUMS của %s không hợp lệ", name)
		}
		got := sha256.Sum256(data)
		if !bytes.Equal(got[:], want) {
			return fmt.Errorf("%s sai mã SHA-256 (tải hỏng hoặc bị thay đổi): không cài", name)
		}
		return nil
	}
	return fmt.Errorf("SHA256SUMS không có %s: không cài", name)
}
