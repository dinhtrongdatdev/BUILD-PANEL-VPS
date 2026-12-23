package nginx

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits for one API of a website, and room kept for the APIs that matter
// most. nginx has no priorities: what it can do is refuse (429) a visitor
// who asks too often, refuse what an API is asked beyond a number of
// requests at once, and hold everything but the important APIs to a number
// at once, so that they always find the application with room to answer.

// AssetExts are the files that are not APIs.
const AssetExts = `css|js|mjs|map|jpe?g|png|gif|webp|avif|ico|svg|woff2?|ttf|otf|eot|mp4|webm|mp3|ogg|pdf|txt|xml`

var reAsset = regexp.MustCompile(`(?i)\.(?:` + AssetExts + `)$`)

// IsAsset tells the path of an image, script or other file.
func IsAsset(path string) bool { return reAsset.MatchString(path) }

const (
	MaxAPIRules  = 20
	MaxAPIPerMin = MaxRate * 60
	MaxAPIConns  = 100000
)

// APIRule is one API: First has room kept for it; otherwise PerMin is how
// many requests a minute one address may make and Conns how many of all
// visitors are answered at once (0 = not limited).
type APIRule struct {
	Path   string // "/api/user/*": "*" is any one part
	First  bool
	PerMin int
	Conns  int
	// CacheSec keeps its answer for whoever is not signed in (speed.go).
	CacheSec int `json:",omitempty"`
}

// NormalizeAPIPath checks the path of a rule.
func NormalizeAPIPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	if !strings.HasPrefix(p, "/") || len(p) > 200 || !utf8.ValidString(p) || strings.Contains(p, "//") {
		return "", errors.New("đường dẫn API phải bắt đầu bằng / và dài tối đa 200 ký tự")
	}
	for _, r := range p {
		if !unicode.IsPrint(r) || strings.ContainsRune("\"'\\{};?#", r) {
			return "", errors.New("đường dẫn API có ký tự không dùng được")
		}
	}
	if IsAsset(p) {
		return "", errors.New("đây là file tĩnh, không phải API")
	}
	return p, nil
}

// apiRegex matches the API in any case and with or without a last slash:
// many applications answer all of those the same.
func apiRegex(p string) string {
	if p == "/" {
		return "^/$"
	}
	parts := strings.Split(p[1:], "/")
	for i, s := range parts {
		if s == "*" {
			parts[i] = "[^/]+"
		} else {
			parts[i] = regexp.QuoteMeta(s)
		}
	}
	return "^/" + strings.Join(parts, "/") + "/?$"
}

func (s Site) checkAPIRules() (Site, error) {
	if len(s.APIRules) > MaxAPIRules {
		return s, fmt.Errorf("mỗi website đặt mức cho tối đa %d API", MaxAPIRules)
	}
	rules := slices.Clone(s.APIRules)
	seen, first := map[string]bool{}, false
	for i := range rules {
		r := &rules[i]
		p, err := NormalizeAPIPath(r.Path)
		if err != nil {
			return s, err
		}
		if r.Path = p; seen[p] {
			return s, fmt.Errorf("API %s được đặt hai lần", p)
		}
		seen[p] = true
		if r.CacheSec < 0 || r.CacheSec > MaxCacheSec {
			return s, fmt.Errorf("thời gian đệm phải từ 1 đến %d giây", MaxCacheSec)
		}
		if r.First {
			first, r.PerMin, r.Conns = true, 0, 0
			continue
		}
		if r.PerMin < 0 || r.PerMin > MaxAPIPerMin || r.Conns < 0 || r.Conns > MaxAPIConns || r.PerMin+r.Conns+r.CacheSec == 0 {
			return s, errors.New("giới hạn của API không hợp lệ")
		}
	}
	if s.OthersMax < 0 || s.OthersMax > MaxAPIConns || first && s.OthersMax == 0 {
		return s, errors.New("số request cùng lúc của phần còn lại không hợp lệ")
	}
	if !first {
		s.OthersMax = 0
	}
	// nginx takes the first that matches: whole names before "*".
	slices.SortStableFunc(rules, func(a, b APIRule) int {
		if n := strings.Count(a.Path, "*") - strings.Count(b.Path, "*"); n != 0 {
			return n
		}
		return strings.Compare(a.Path, b.Path)
	})
	s.APIRules = rules
	return s, nil
}

// apiVar starts the names of a site's variables and zones. A site's name is
// too long for nginx's table of variables, so it is a hash.
func apiVar(site string) string {
	h := sha256.Sum256([]byte(site))
	return "vpanel_a" + hex.EncodeToString(h[:6])
}

// apiZones is what goes before the server blocks. A zone keeps its key
// whatever the rules become: nginx does not reload a file that changes the
// key of a zone in use.
func (s Site) apiZones(w func(string, ...any)) {
	if len(s.APIRules) == 0 {
		return
	}
	v := apiVar(s.Name)
	w("# Mức của từng API (sửa trong panel: Website → API)")
	w("map $uri $%s {", v)
	w("\tdefault \"\";")
	for i, r := range s.APIRules {
		class := fmt.Sprint(i + 1)
		if r.First {
			class = "first"
		}
		w("\t\"~*%s\" %s;", apiRegex(r.Path), class)
	}
	w("\t\"~*\\.(?:%s)$\" file;", AssetExts)
	w("\t\"~^/\\.well-known/acme-challenge/\" file;")
	w("}")
	for i, r := range s.APIRules {
		if r.PerMin > 0 {
			w("map $%s $%s_r%d {", v, v, i+1)
			w("\tdefault \"\";")
			w("\t%d $binary_remote_addr;", i+1)
			w("}")
			w("limit_req_zone $%s_r%d zone=%s_r%d:1m rate=%dr/m;", v, i+1, v, i+1, r.PerMin)
		}
		if r.Conns > 0 {
			w("map $%s $%s_c%d {", v, v, i+1)
			w("\tdefault \"\";")
			w("\t%d 1;", i+1)
			w("}")
			w("limit_conn_zone $%s_c%d zone=%s_c%d:1m;", v, i+1, v, i+1)
		}
	}
	if s.OthersMax > 0 {
		// WebSockets and event streams stay open for hours without work:
		// counted, they alone would fill the number.
		w("map \"$%s|$http_upgrade|$http_accept\" $%s_o {", v, v)
		w("\tdefault 1;")
		w("\t\"~^(?:first|file)\\|\" \"\";")
		w("\t\"~*^[0-9]*\\|websocket\\|\" \"\";")
		w("\t\"~*^[0-9]*\\|[^|]*\\|text/event-stream\" \"\";")
		w("}")
		w("limit_conn_zone $%s_o zone=%s_o:1m;", v, v)
	}
}

// apiLimits is what goes in the server blocks that answer.
func (s Site) apiLimits(w func(string, ...any)) {
	if len(s.APIRules) == 0 {
		return
	}
	v := apiVar(s.Name)
	if s.RateLimit == 0 { // set with the website's own limit otherwise
		w("\tlimit_req_status 429;")
	}
	w("\tlimit_conn_status 429;")
	w("\tlimit_conn_log_level warn;")
	for i, r := range s.APIRules {
		if r.PerMin > 0 {
			// A page may ask an API a few times at once.
			w("\tlimit_req zone=%s_r%d burst=%d nodelay;", v, i+1, min(max(r.PerMin/4, 5), MaxBurst))
		}
		if r.Conns > 0 {
			w("\tlimit_conn %s_c%d %d;", v, i+1, r.Conns)
		}
	}
	if s.OthersMax > 0 {
		w("\tlimit_conn %s_o %d;", v, s.OthersMax)
	}
}
