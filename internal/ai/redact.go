package ai

import (
	"regexp"
	"slices"
	"strings"
)

// Hidden stands where a secret was.
const Hidden = "[đã che]"

// What is taken out of every text before it leaves the VPS. A log line is
// written by whoever visits a website and by every program on it, so this
// looks for the shapes of secrets, not for the places they come from.
var secretShapes = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----.*?(-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----|$)`), Hidden},
	// scheme://user:password@host
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]{1,20}://[^\s:/@"']{0,100}):[^\s/@"']{1,300}@`), "${1}:" + Hidden + "@"},
	{regexp.MustCompile(`(?i)\b(bearer|basic|digest)\s+[A-Za-z0-9._~+/=-]{8,}`), "${1} " + Hidden},
	{regexp.MustCompile(`(?i)\b((?:set-)?cookie|(?:proxy-)?authorization)(["']?\s*[:=]\s*)[^\r\n]+`), "${1}${2}" + Hidden},
	// name=value, "name": "value", name: value, name%3Dvalue
	{regexp.MustCompile(`(?i)([a-z0-9_.-]{0,40}(?:passwd|password|passphrase|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|auth[_-]?key|app[_-]?key|encryption[_-]?key|credential|session[_-]?id|sessid|signature|mat[_-]?khau|otp)[a-z0-9_.-]{0,20}["']?\]?\s*(?:=>|[:=]|%3d)\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s"'&,;)}\]]+)`), "${1}" + Hidden},
	// Keys that can be told by how they begin, and signed tokens.
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?`), Hidden},
	{regexp.MustCompile(`\b(?:sk|pk|rk|whsec)[-_][A-Za-z0-9_-]{16,}|\b(?:gh[pousr]_|github_pat_|glpat-|xox[abprs]-|npm_|AKIA|ASIA|AIza|ya29\.|SG\.|hf_|vpk_)[A-Za-z0-9_.-]{12,}`), Hidden},
	{regexp.MustCompile(`\b[0-9]{6,12}:[A-Za-z0-9_-]{30,}\b`), Hidden}, // a Telegram bot
}

var (
	reEmail = regexp.MustCompile(`\b([A-Za-z0-9])[A-Za-z0-9._%+-]*@([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,})\b`)
	reLong  = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`)
	reCard  = regexp.MustCompile(`\b(?:[0-9][ -]?){12,18}[0-9]\b`)
)

// Redactor takes secrets out: Known are those the panel knows by heart (the
// values of the projects' variables, its own passwords).
type Redactor struct{ known *strings.Replacer }

// shortest value of a variable worth looking for: "true" or "8080" is
// everywhere.
const minKnown = 6

func NewRedactor(known []string) *Redactor {
	known = slices.DeleteFunc(slices.Clone(known), func(s string) bool { return len(s) < minKnown || plain(s) })
	// The longest first, so that a value inside another leaves no rest.
	slices.SortFunc(known, func(a, b string) int { return len(b) - len(a) })
	known = slices.Compact(known)
	pairs := make([]string, 0, len(known)*2)
	for _, s := range known {
		pairs = append(pairs, s, Hidden)
	}
	return &Redactor{known: strings.NewReplacer(pairs...)}
}

// plain is a value that says nothing: a word, a number, a folder.
func plain(s string) bool {
	word, num := true, true
	for _, r := range s {
		word = word && (r >= 'a' && r <= 'z')
		num = num && (r >= '0' && r <= '9' || r == '.')
	}
	return num || word && len(s) < 12 || strings.HasPrefix(s, "/") && !strings.ContainsAny(s, "=@: ")
}

// Text takes the secrets out of s.
func (r *Redactor) Text(s string) string {
	if r != nil && r.known != nil {
		s = r.known.Replace(s)
	}
	for _, p := range secretShapes {
		s = p.re.ReplaceAllString(s, p.to)
	}
	s = reEmail.ReplaceAllString(s, "${1}…@${2}")
	s = reLong.ReplaceAllStringFunc(s, func(w string) string {
		if random(w) {
			return Hidden
		}
		return w
	})
	return reCard.ReplaceAllStringFunc(s, func(w string) string {
		if luhn(w) {
			return Hidden
		}
		return w
	})
}

// random tells a key from a long name: it mixes digits with letters all
// along, where a name has words.
func random(s string) bool {
	digits, turns := 0, 0
	for i := 0; i < len(s); i++ {
		d := s[i] >= '0' && s[i] <= '9'
		if d {
			digits++
		}
		if i > 0 && d != (s[i-1] >= '0' && s[i-1] <= '9') {
			turns++
		}
	}
	return digits >= 4 && turns >= 6
}

// luhn is the check of a card's number.
func luhn(s string) bool {
	sum, n := 0, 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		d := int(s[i] - '0')
		if n%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum, n = sum+d, n+1
	}
	return n >= 13 && n <= 19 && sum%10 == 0 && sum > 0
}
