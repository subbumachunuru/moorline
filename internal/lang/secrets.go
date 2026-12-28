package lang

import (
	"regexp"
	"strings"
)

// Secret is a kind of key that can be told by its looks.
type Secret struct {
	Name string
	RE   *regexp.Regexp
}

const keyBegin = `-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`

// Secrets lists the keys moorline knows.
var Secrets = []Secret{
	{"an AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{50,})`)},
	{"an Anthropic key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	{"an OpenAI key", regexp.MustCompile(`\bsk-(proj-)?[A-Za-z0-9_-]{32,}`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{20,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`)},
	{"a live Stripe key", regexp.MustCompile(`\b[rs]k_live_[A-Za-z0-9]{20,}`)},
	{"a private key", regexp.MustCompile(keyBegin)},
}

const (
	hidden      = "(hidden)"
	secretNames = `(?:passw(?:or)?d|passphrase|secret|api_?key|auth_?token|access_?token|(?:access|private|signing|encryption)_?key)`
)

var (
	keyBeginRE = regexp.MustCompile(keyBegin)
	// A whole key on one line, its line breaks escaped or turned into spaces.
	keyInlineRE = regexp.MustCompile(keyBegin + `[A-Za-z0-9+/=\\ ]*-----END [A-Z0-9 ]*-----`)
	keyEndRE    = regexp.MustCompile(`-----END [A-Z0-9 ]*-----`)
	keyRunRE    = regexp.MustCompile(`[A-Za-z0-9+/]{16,}={0,2}`)
	keyTailRE   = regexp.MustCompile(`^[\s"'+,\\]*[A-Za-z0-9+/]+={0,2}[\s"'+,;\\n]*$`)

	quotedRE = regexp.MustCompile("(?im)" + secretNames + `[\w-]*["']?\s*(?::\s*[\w.\[\]<>| ?]+=|:=|=>|[:=])\s*[bfru]?["'` + "`]([^\"'`\\s…]{8,})(?:[\"'`…]|$)")
	// KEY=value and "key: value" lines, as in .env and YAML files.
	bareRE = regexp.MustCompile(`(?im)^[\s+-]*(?:export\s+)?["']?[\w.-]*` + secretNames + `[\w-]*["']?[ \t]*[:=][ \t]*([^\s"'` + "`" + `#,;(){}\[\]$<]{8,})[ \t\r]*(?:#.*)?$`)
)

// HideSecrets replaces anything that looks like a key or a password, so that
// no message can print one, wherever its text came from. It keeps line breaks
// as they are. Call it before a text is shortened: half a key is a leak too,
// and harder to recognise.
func HideSecrets(s string) string {
	if strings.Contains(s, "PRIVATE KEY") {
		s = hideKeys(s)
	}
	for _, k := range Secrets {
		s = k.RE.ReplaceAllString(s, hidden)
	}
	s = hideGroup(quotedRE, s, func(v string) bool { return len(v) >= 12 || Varied(v) })
	return hideGroup(bareRE, s, Varied)
}

// hideGroup hides what the first group of a pattern matched.
func hideGroup(re *regexp.Regexp, s string, bad func(string) bool) string {
	var b strings.Builder
	at := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		if v := s[m[2]:m[3]]; v != hidden && bad(v) {
			b.WriteString(s[at:m[2]] + hidden)
			at = m[3]
		}
	}
	return b.String() + s[at:]
}

// hideKeys hides private keys, line by line. Only what looks like key
// material goes: markers put around ordinary code must not hide that code
// from a reviewer.
func hideKeys(s string) string {
	s = keyInlineRE.ReplaceAllString(s, hidden)
	lines := strings.Split(s, "\n")
	in, misses := false, 0
	for i, l := range lines {
		from := 0
		if m := keyBeginRE.FindStringIndex(l); m != nil {
			in, misses, from = true, 0, m[1]
			l = l[:m[0]] + hidden + l[m[1]:]
			from = m[0] + len(hidden)
		} else if !in {
			continue
		}
		head, rest := l[:from], l[from:]
		tail := ""
		end := keyEndRE.FindStringIndex(rest)
		if end != nil {
			rest, tail = rest[:end[0]], rest[end[0]:]
		}
		t := keyRunRE.ReplaceAllString(rest, hidden)
		if t == rest && from == 0 && misses == 0 && end == nil && keyTailRE.MatchString(rest) {
			t = hidden // the short last line of a key
		}
		if t == rest && from == 0 {
			misses++
		} else {
			misses = 0
		}
		lines[i] = head + t + tail
		if end != nil || misses > 4 {
			in = false
		}
	}
	return strings.Join(lines, "\n")
}

// Varied tells a random value from a word or a path.
func Varied(s string) bool {
	digits, letters, distinct := 0, 0, map[rune]bool{}
	for _, r := range s {
		distinct[r] = true
		if r >= '0' && r <= '9' {
			digits++
		} else if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			letters++
		}
	}
	return digits >= 2 && letters >= 4 && len(distinct) >= 8 && !strings.ContainsAny(s, "/ .(")
}
