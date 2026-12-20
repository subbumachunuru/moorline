package work

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// riskyEdits compares the old and new version of every changed function.
func (p *Project) riskyEdits(d *Delta, v *lang.Versions, added map[string][]gitx.Line) []Finding {
	var out []Finding
	for _, f := range d.Files {
		for _, e := range v.Edits(f) {
			if e.Async != "" && !(p.isAsync(e.Async) && isAdded(added[f], e.Line)) {
				continue
			}
			level := "warn"
			if e.Minor {
				level = "info"
			}
			text := e.Text
			if e.Sym != "" {
				text = e.Sym + ": " + text
			}
			out = append(out, Finding{Level: level, Kind: e.Kind, Path: f, Line: e.Line, Sym: e.Sym, Text: text})
		}
	}
	return out
}

func isAdded(lines []gitx.Line, n int) bool {
	i := sort.Search(len(lines), func(i int) bool { return lines[i].N >= n })
	return i < len(lines) && lines[i].N == n
}

var promiseRE = regexp.MustCompile(`\basync\b|:\s*Promise<|\bTask(<|\s)`)

// isAsync is true when everything with this name is asynchronous.
func (p *Project) isAsync(name string) bool {
	ids := p.Ix.Named(name)
	for _, id := range ids {
		if !promiseRE.MatchString(p.Ix.Syms[id].Sig) {
			return false
		}
	}
	return len(ids) > 0
}

// missedPlaces follows changes to types: a field that went away but is still
// used, and a new value that code handling the other values does not know.
func (p *Project) missedPlaces(d *Delta) []Finding {
	var out []Finding
	for _, f := range d.Files {
		was := d.Was[f]
		if from, ok := d.Moved[f]; ok {
			was = d.Was[from]
		}
		fi, ok := p.Ix.ByPath[f]
		if was == nil || !ok || was.Test {
			continue
		}
		cur := p.Ix.Files[fi]
		old := map[string]*lang.Symbol{}
		groups := map[string][]string{}
		for i := range was.Symbols {
			s := &was.Symbols[i]
			old[s.Qual()] = s
			if s.Group != "" {
				groups[s.Group] = append(groups[s.Group], s.Name)
			}
		}
		fresh := map[string][]string{}
		for i := range cur.Symbols {
			s := &cur.Symbols[i]
			o := old[s.Qual()]
			if s.Group != "" && o == nil && len(groups[s.Group]) > 1 {
				fresh[s.Group] = append(fresh[s.Group], s.Name)
			}
			if o == nil || len(o.Members) == 0 {
				continue
			}
			gone, more := minus(o.Members, s.Members), minus(s.Members, o.Members)
			for _, m := range gone {
				if left := p.usesMember(fi, s, m); len(left) > 0 {
					out = append(out, Finding{Level: "warn", Kind: "missed", Path: f, Line: s.Line, Sym: s.Qual(),
						Text: fmt.Sprintf("%s no longer has %s, but it is still used by: %s", s.Name, m, some(left, 5))})
				}
			}
			if isValues(s) && len(more) > 0 && len(gone) < len(o.Members) {
				out = append(out, p.partialHandlers(f, fi, s.Name, s.Line, o.Members, more)...)
			}
		}
		for g, more := range fresh {
			line := 0
			for i := range cur.Symbols {
				if cur.Symbols[i].Name == more[0] {
					line = cur.Symbols[i].Line
				}
			}
			out = append(out, p.partialHandlers(f, fi, g, line, groups[g], more)...)
		}
	}
	return out
}

// isValues is true for types whose members are values: enums and unions.
func isValues(s *lang.Symbol) bool {
	if len(s.Members) > 0 && strings.ContainsAny(s.Members[0][:1], `"'`) {
		return true
	}
	return regexp.MustCompile(`\benum\b|Enum\)`).MatchString(s.Sig)
}

func minus(a, b []string) []string {
	has := map[string]bool{}
	for _, x := range b {
		has[x] = true
	}
	var out []string
	for _, x := range a {
		if !has[x] {
			out = append(out, x)
		}
	}
	return out
}

// reaches reports whether one file uses another, or is the same file.
func (p *Project) reaches(from, to int) bool {
	return from == to || p.Ix.Deps[from][to] > 0
}

func (p *Project) usesMember(file int, t *lang.Symbol, member string) []string {
	for _, id := range p.Ix.SymbolsOf(file) { // a field that became a method
		if s := p.Ix.Syms[id]; s.Owner == t.Qual() && s.Name == member {
			return nil
		}
	}
	if strings.ContainsAny(member[:1], `"'`) {
		return nil // strings are too common to pin on one type
	}
	var out []string
	for i := range p.Ix.Syms {
		s := p.Ix.Syms[i]
		if !p.reaches(s.File, file) {
			continue
		}
		for _, r := range s.Refs {
			if r.Name == member && (r.Qual == t.Name || s.Owner == t.Qual() && (r.Qual == "this" || r.Qual == "self")) {
				out = append(out, p.Ix.ID(i))
				break
			}
		}
	}
	return out
}

// partialHandlers finds code that handles most of a type's old values, and
// so probably meant all of them, but not the new ones.
func (p *Project) partialHandlers(f string, file int, typ string, line int, old, more []string) []Finding {
	if len(old) < 2 {
		return nil
	}
	bare := func(l []string) []string {
		var out []string
		for _, x := range l {
			out = append(out, strings.Trim(x, "\"'`"))
		}
		return out
	}
	quoted := strings.ContainsAny(old[0][:1], "\"'`")
	old, more = bare(old), bare(more)
	short := typ[strings.LastIndexByte(typ, '.')+1:]
	var left []string
	for i, g := range p.Ix.Files {
		if g.Test || g.Lang == "text" || !p.reaches(i, file) {
			continue
		}
		var lits map[string]map[string]int
		if quoted {
			b, err := p.Read(g.Path)
			if err != nil {
				continue
			}
			lits = lang.Strings(g.Path, b)
		}
		for _, id := range p.Ix.SymbolsOf(i) {
			s := p.Ix.Syms[id]
			if (i == file && (s.Name == short || s.Group == typ)) || s.Kind == "class" {
				continue
			}
			uses := func(v string) bool {
				if _, ok := lits[s.Qual()][v]; ok {
					return true
				}
				for _, r := range s.Refs {
					if r.Name == v && (r.Qual == "" || r.Qual == short || !quoted && r.Qual != "?" && strings.ToLower(r.Qual) == r.Qual && s.Group == "" && p.Ix.Files[file].Lang == "go") {
						return true
					}
				}
				return false
			}
			n := 0
			for _, v := range old {
				if uses(v) {
					n++
				}
			}
			if n < 2 || n*10 < len(old)*6 {
				continue
			}
			for _, v := range more {
				if !uses(v) {
					left = append(left, p.Ix.ID(id))
					break
				}
			}
		}
	}
	if len(left) == 0 {
		return nil
	}
	return []Finding{{Level: "warn", Kind: "missed", Path: f, Line: line, Sym: typ,
		Text: fmt.Sprintf("%s gained %s. This code handles the other values but not that: %s", typ, strings.Join(more, ", "), some(left, 5))}}
}

var secretRE = []struct {
	name string
	re   *regexp.Regexp
}{
	{"an AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{50,})`)},
	{"an Anthropic key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	{"an OpenAI key", regexp.MustCompile(`\bsk-(proj-)?[A-Za-z0-9_-]{32,}`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{20,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[A-Za-z0-9_-]{35}`)},
	{"a live Stripe key", regexp.MustCompile(`\b[rs]k_live_[A-Za-z0-9]{20,}`)},
	{"a private key", regexp.MustCompile(`-----BEGIN ([A-Z]+ )?PRIVATE KEY-----`)},
}

var (
	passwordRE = regexp.MustCompile(`(?i)(passw(?:or)?d|secret|api_?key|auth_?token|access_?token|private_?key)["']?\s*(?::=|=>|[:=])\s*["']([^"'\s]{12,})["']`)
	fakeRE     = regexp.MustCompile(`(?i)example|sample|dummy|fake|placeholder|changeme|your[_-]|xxxx|\$\{|<|process\.env|test|\*\*\*|0{8}|1234`)
	debugRE    = regexp.MustCompile(`^\s*(debugger;?|breakpoint\(\)|binding\.pry|(import pdb;? ?)?pdb\.set_trace\(\))\s*$`)
)

// HideSecrets replaces anything that looks like a key or a password, so
// that no message can print one, wherever its text came from.
func HideSecrets(s string) string {
	for _, k := range secretRE {
		s = k.re.ReplaceAllString(s, "(hidden)")
	}
	return passwordRE.ReplaceAllStringFunc(s, func(m string) string {
		v := passwordRE.FindStringSubmatch(m)[2]
		return strings.Replace(m, v, "(hidden)", 1)
	})
}

// leftovers looks for things that should never be committed.
func leftovers(d *Delta, added map[string][]gitx.Line) []Finding {
	var out []Finding
	for _, f := range d.Files {
		base := strings.ToLower(path.Base(f))
		sample := lang.IsTest(f) || strings.Contains(base, "example") || strings.Contains(base, "sample")
		half := false
		for _, l := range added[f] {
			if len(l.Text) > 4000 {
				continue
			}
			found := func(level, kind, text string) {
				out = append(out, Finding{Level: level, Kind: kind, Path: f, Line: l.N, Text: text})
			}
			known := false
			for _, s := range secretRE {
				if m := s.re.FindString(l.Text); m != "" && !strings.Contains(strings.ToUpper(m), "EXAMPLE") {
					// The secret itself is never printed.
					level := "error"
					if sample && s.name == "a private key" {
						level = "info" // tests of TLS code need keys
					}
					found(level, "secret", "this looks like "+s.name+". Remove it, and replace it wherever it is in use")
					known = true
					break
				}
			}
			if m := passwordRE.FindStringSubmatch(l.Text); !known && !sample && m != nil && !fakeRE.MatchString(l.Text) && varied(m[2]) {
				found("warn", "secret", "a "+strings.ToLower(m[1])+" seems to be written into the file. Should it come from the environment?")
			}
			if strings.HasPrefix(l.Text, "<<<<<<< ") {
				half = true
			} else if half && strings.HasPrefix(l.Text, ">>>>>>> ") {
				found("error", "leftover", "a merge conflict was left unresolved")
				half = false
			}
			if debugRE.MatchString(l.Text) && lang.Detect(f) != "text" {
				found("warn", "leftover", "a debugger stop was left in")
			}
		}
	}
	return out
}

// varied tells a random value from a word or a path.
func varied(s string) bool {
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

var (
	envRE    = regexp.MustCompile(`(?:process\.env\.|process\.env\[["']|os\.getenv\(["']|os\.environ(?:\.get)?[\[(]["']|os\.(?:Getenv|LookupEnv)\("|System\.getenv\("|env::var\("|GetEnvironmentVariable\(")([A-Z][A-Z0-9_]{2,})`)
	knownEnv = map[string]bool{"HOME": true, "PATH": true, "USER": true, "NODE_ENV": true, "DEBUG": true, "PWD": true, "SHELL": true, "TMPDIR": true, "TERM": true, "PORT": true, "LANG": true, "NO_COLOR": true, "CI": true}
)

// undocumentedEnv finds settings the code now needs that no document or
// config mentions: they work for whoever wrote them and fail on deploy.
func (p *Project) undocumentedEnv(d *Delta, added map[string][]gitx.Line) []Finding {
	var out []Finding
	seen := map[string]bool{}
	for _, f := range d.Files {
		if l := lang.Detect(f); l == "" || l == "text" || lang.IsTest(f) {
			continue
		}
		for _, l := range added[f] {
			for _, m := range envRE.FindAllStringSubmatch(l.Text, 4) {
				name := m[1]
				if seen[name] || knownEnv[name] || strings.HasPrefix(name, "GITHUB_") || strings.Contains(string(d.Old[f])+string(d.Old[d.Moved[f]]), name) {
					continue
				}
				seen[name] = true
				if !p.Repo.Mentions(p.Commit, name, "*.md", "*.rst", "*.txt", "*.env*", "*.y*ml", "*.toml", "*.json", ":(exclude)*lock*", "*.tf", "*.sh", "*ockerfile*", "*akefile*", "*.ini", "*.cfg") {
					out = append(out, Finding{Level: "info", Kind: "env", Path: f, Line: l.N,
						Text: "needs the setting " + name + ", which no document or config mentions. What happens where it is not set?"})
				}
			}
		}
	}
	return out
}

// changedFuncs lists changed functions that are worth a test.
func (p *Project) changedFuncs(d *Delta) []int {
	var out []int
	for _, c := range d.Symbols {
		i, ok := p.Ix.ByPath[c.Path]
		if !ok || c.Kind == Removed || p.Ix.Files[i].Test {
			continue
		}
		for _, id := range p.Ix.SymbolsOf(i) {
			s := p.Ix.Syms[id]
			if s.Qual() == c.Sym && (s.Kind == "func" || s.Kind == "method") && s.Name != "main" && s.Name != "init" &&
				(s.End-s.Line >= 2 || len(s.Refs) >= 4) {
				out = append(out, id)
			}
		}
	}
	return out
}

// testedBy lists the tests that reach a symbol, nearest first. Helpers deep
// inside a package are often tested through several layers.
func (p *Project) testedBy(id int) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range p.Callers([]int{id}, 8) {
		f, _, _ := strings.Cut(c.ID, "#")
		if c.Test && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func (p *Project) hasTests() bool {
	for _, f := range p.Ix.Files {
		if f.Test && f.Lang != "text" {
			return true
		}
	}
	return false
}

// untested reports, once for the whole change, what no test covers.
func (p *Project) untested(d *Delta) []Finding {
	if !p.hasTests() {
		return nil
	}
	testChanged := false
	for _, f := range d.Files {
		testChanged = testChanged || lang.IsTest(f)
	}
	var none, stale []string
	for _, id := range p.changedFuncs(d) {
		if len(p.testedBy(id)) == 0 {
			none = append(none, p.Ix.ID(id))
		} else if !testChanged {
			stale = append(stale, p.Ix.ID(id))
		}
	}
	var out []Finding
	if len(none) > 0 {
		out = append(out, Finding{Level: "info", Kind: "untested", Text: "no test seems to reach: " + some(none, 6)})
	}
	if len(stale) > 0 {
		out = append(out, Finding{Level: "info", Kind: "untested", Text: "changed, with no test changed or added: " + some(stale, 6)})
	}
	return out
}

// ignoreMark silences findings on its own line and the one below. It never
// silences an error, a secret or a project rule: whoever writes the code
// writes the mark too, so the most serious findings cannot be waved away.
const ignoreMark = "moor:ignore"

func (p *Project) dropIgnored(fs []Finding) []Finding {
	lines := map[string][]string{}
	out := fs[:0]
	silenced := 0
	for _, f := range fs {
		if f.Path != "" && f.Line > 0 && f.Level != "error" && f.Kind != "secret" && f.Kind != "rule" {
			l, ok := lines[f.Path]
			if !ok {
				if b, err := p.Read(f.Path); err == nil && strings.Contains(string(b), ignoreMark) {
					l = strings.Split(string(b), "\n")
				}
				lines[f.Path] = l
			}
			if f.Line <= len(l) && (strings.Contains(l[f.Line-1], ignoreMark) || f.Line > 1 && strings.Contains(l[f.Line-2], ignoreMark)) {
				silenced++
				continue
			}
		}
		out = append(out, f)
	}
	if silenced > 0 {
		out = append(out, Finding{Level: "info", Kind: "ignored", Text: fmt.Sprintf("%d %s silenced with %s", silenced, plural(silenced, "finding was", "findings were"), ignoreMark)})
	}
	return out
}
