package lang

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Edit is a change inside one function that often turns out to be a mistake.
type Edit struct {
	Kind string // access, guard, boundary, logic, errors, await, cleanup, test
	Sym  string // "" for code outside any definition
	Line int    // in the new version
	Text string
	// Async names a function that is now called without await. The caller
	// must confirm that it really is asynchronous.
	Async string
	// Minor marks an edit that is usually fine.
	Minor bool
}

// part is one piece of code to compare: a function, or a file's loose code.
type part struct {
	sym  string
	line int
	toks []token
}

var operators = []string{"===", "!==", "...", "**=", "<<=", ">>=", "&&=", "||=", "??=",
	">=", "<=", "==", "!=", "&&", "||", "??", "?.", "+=", "-=", "*=", "/=", "++", "--", ":="}

// joinOperators turns ">" "=" into ">=". The lexer keeps them apart, and
// fingerprints saved in notes depend on that, so it is done only here.
func joinOperators(toks []token) []token {
	out := make([]token, 0, len(toks))
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tPunct && t.text != "" && t.text[0] >= 'a' && t.text[0] <= 'z' {
			t.kind = tIdent // Go's scanner sets keywords apart
		}
		if t.kind == tPunct {
			for _, op := range operators {
				n, j := len(t.text), i+1
				for n < len(op) && j < len(toks) && toks[j].kind == tPunct && toks[j].off == toks[j-1].end {
					n += len(toks[j].text)
					j++
				}
				if j > i+1 && n == len(op) && toks[i].end <= toks[j-1].end {
					var b strings.Builder
					for _, x := range toks[i:j] {
						b.WriteString(x.text)
					}
					if b.String() == op {
						t.text, t.end = op, toks[j-1].end
						i = j - 1
						break
					}
				}
			}
		}
		out = append(out, t)
	}
	return out
}

// parts splits a file into pieces that can be compared: functions, what a
// class holds besides its methods, and code outside every definition ("").
// Overloads share a name.
func (s *source) parts() map[string][]part {
	out := map[string][]part{}
	for i := range s.file.Symbols {
		y := &s.file.Symbols[i]
		lo, hi := s.spans[i][0], s.spans[i][1]
		toks := s.toks[lo:hi]
		if y.Kind == "type" || y.Kind == "class" {
			inner := make([]bool, hi-lo)
			for j := range s.file.Symbols {
				if a, b := s.spans[j][0], s.spans[j][1]; a >= lo && b <= hi && b-a < hi-lo {
					for k := a; k < b; k++ {
						inner[k-lo] = true
					}
				}
			}
			var own []token
			for k, t := range toks {
				if !inner[k] {
					own = append(own, t)
				}
			}
			toks = own
		}
		out[y.Qual()] = append(out[y.Qual()], part{y.Qual(), y.Line, joinOperators(toks)})
	}
	if len(s.loose) > 0 {
		out[""] = []part{{"", s.loose[0].line, joinOperators(s.loose)}}
	}
	return out
}

// pair matches the old and new versions of functions that share a name. It
// returns the old version for each new one, or nil when there is none.
func pair(old, cur []part) []*part {
	out := make([]*part, len(cur))
	used := make([]bool, len(old))
	match := func(same func(a, b part) bool) {
		for i := range cur {
			for j := range old {
				if out[i] == nil && !used[j] && same(old[j], cur[i]) {
					out[i], used[j] = &old[j], true
				}
			}
		}
	}
	head := func(p part) string {
		for i, t := range p.toks {
			if t.text == "(" {
				return key(p.toks[:min(closing(p.toks, i)+1, len(p.toks))])
			}
		}
		return ""
	}
	match(func(a, b part) bool { return sameTokens(a.toks, b.toks) })
	if len(old) == len(cur) || len(old) > 1 || len(cur) > 1 {
		match(func(a, b part) bool { return head(a) == head(b) })
	}
	if len(old) == len(cur) {
		match(func(a, b part) bool { return true })
	}
	return out
}

// Versions holds the code files of one change, before and after.
type Versions struct {
	old, cur   map[string]*source
	moved      map[string]string  // new path -> old path
	oldT, curT map[string][]token // every token, operators joined
}

// NewVersions reads both sides of a change: path -> contents. A path that is
// on one side only was added or removed, unless moved leads to its old path.
func NewVersions(old, cur map[string][]byte, moved map[string]string) *Versions {
	v := &Versions{map[string]*source{}, map[string]*source{}, moved, map[string][]token{}, map[string][]token{}}
	for p, b := range old {
		v.old[p] = read(p, b)
		v.oldT[p] = joinOperators(v.old[p].toks)
	}
	for p, b := range cur {
		v.cur[p] = read(p, b)
		v.curT[p] = joinOperators(v.cur[p].toks)
	}
	return v
}

// before returns the version of a file that came before its current one.
func (v *Versions) before(path string) *source {
	if a := v.old[path]; a != nil {
		return a
	}
	if from, ok := v.moved[path]; ok {
		return v.old[from]
	}
	return nil
}

// Edits compares the two versions of one file.
func (v *Versions) Edits(path string) []Edit {
	b, a := v.cur[path], v.before(path)
	if b == nil && a != nil && a.file.Test { // the whole test file is gone
		c := &comparer{new: &source{file: a.file}, all: v}
		c.lostTests(path, a, &source{file: &File{}})
		return c.out
	}
	if b == nil || len(b.toks) == 0 {
		return nil
	}
	before := map[string][]part{}
	if a != nil {
		before = a.parts()
	}
	c := &comparer{new: b, all: v}
	after := b.parts()
	for _, q := range append([]string{""}, qualsInOrder(b.file)...) {
		now := after[q]
		delete(after, q)
		for i, was := range pair(before[q], now) {
			p, o := now[i], part{}
			if len(p.toks) == 0 {
				continue
			}
			if was != nil {
				o = *was
			}
			if b.file.Test {
				c.skipped(o, p)
				continue
			}
			c.emptyHandlers(o, p)
			c.floating(o, p)
			if was != nil && !sameTokens(o.toks, p.toks) {
				c.tested = tests(p.toks)
				c.guards(o, p)
				c.awaits(o, p)
				c.flips(o, p)
				c.handlers(o, p)
				c.cleanup(o, p)
			}
		}
	}
	if b.file.Test && a != nil {
		c.lostTests(path, a, b)
	}
	return c.out
}

func qualsInOrder(f *File) []string {
	var out []string
	for i := range f.Symbols {
		out = append(out, f.Symbols[i].Qual())
	}
	return out
}

type comparer struct {
	new    *source
	all    *Versions
	tested []map[string]bool // what the new version still tests
	out    []Edit
}

func (c *comparer) add(kind string, p part, line int, format string, a ...any) {
	if line == 0 {
		line = p.line
	}
	c.out = append(c.out, Edit{Kind: kind, Sym: p.sym, Line: line, Text: fmt.Sprintf(format, a...)})
}

func sameTokens(a, b []token) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].text != b[i].text {
			return false
		}
	}
	return true
}

// show quotes code for a message. Long opaque strings, which may be keys or
// passwords, are never quoted.
func show(toks []token, max int) string {
	var b strings.Builder
	for i, t := range toks {
		if i > 0 && t.off > toks[i-1].end {
			b.WriteByte(' ')
		}
		if t.kind == tString && opaque(t.text) {
			b.WriteString(t.text[:1] + "…" + t.text[len(t.text)-1:])
			continue
		}
		b.WriteString(t.text)
	}
	return oneLine(b.String(), max)
}

// opaque tells a value that may be secret, a long string with no spaces and
// several digits, from a message, a name or a path.
func opaque(s string) bool {
	if len(s) < 18 || strings.ContainsAny(s, " \t\n") {
		return false
	}
	digits := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 2 || strings.Contains(s, "-----")
}

func count(toks []token, names ...string) int {
	n := 0
	for _, t := range toks {
		if t.kind == tString {
			continue
		}
		for _, x := range names {
			if t.text == x {
				n++
			}
		}
	}
	return n
}

// closing finds the bracket that closes the one at i, or len(toks).
func closing(toks []token, i int) int {
	depth := 0
	for j := i; j < len(toks); j++ {
		if toks[j].kind != tPunct {
			continue
		}
		switch toks[j].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth--; depth <= 0 {
				return j
			}
		}
	}
	return len(toks)
}

// closings gives what closing would answer for every token, in one pass.
func closings(toks []token) []int {
	out := make([]int, len(toks)+1)
	out[len(toks)] = len(toks)
	var ends []int // of the brackets that are open, read from the back
	for i := len(toks) - 1; i >= 0; i-- {
		out[i] = out[i+1]
		if toks[i].kind != tPunct {
			continue
		}
		switch toks[i].text {
		case "(", "[", "{":
			out[i] = len(toks)
			if n := len(ends); n > 0 {
				out[i], ends = ends[n-1], ends[:n-1]
			}
		case ")", "]", "}":
			out[i], ends = i, append(ends, i)
		}
	}
	return out
}

// condition is an if or while test, with whether its body leaves early.
type condition struct {
	toks  []token
	line  int
	guard bool
}

var exits = map[string]bool{"return": true, "throw": true, "raise": true, "continue": true, "break": true, "panic": true, "exit": true, "abort": true, "Err": true}

func conditions(toks []token) []condition {
	var out []condition
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tIdent || (t.text != "if" && t.text != "elif" && t.text != "while") || i+1 >= len(toks) {
			continue
		}
		from, end, body := i+1, i+1, 0
		if toks[from].text == "(" {
			end = closing(toks, from)
			// "if (a) && b {" in Go and Rust goes on after the bracket.
			if end+1 < len(toks) && toks[end+1].kind == tPunct && toks[end+1].text != "{" && strings.Contains(" && || == != < > <= >= . ", " "+toks[end+1].text+" ") {
				for end < len(toks) && toks[end].text != "{" {
					end++
				}
				body = end
			} else {
				from, body = from+1, end+1
			}
		} else {
			for end < len(toks) && toks[end].text != "{" && toks[end].text != ":" && toks[end].text != "then" {
				if toks[end].text == "(" || toks[end].text == "[" {
					end = closing(toks, end)
				}
				if toks[min(end, len(toks)-1)].text == ";" { // Go: if x := f(); cond
					from = end + 1
				}
				end++
			}
			body = end
			if !t.first && body < len(toks) && toks[body].text == ":" {
				continue // Python: "a if b else c" or a filter in a comprehension
			}
		}
		if end > len(toks) || from >= end || end-from > 120 {
			continue
		}
		if c := toks[from:end]; toks[min(end, len(toks)-1)].text == "=>" || matchArm(c) {
			continue // a guard on a match arm, not a statement
		}
		c := condition{toks: toks[from:end], line: t.line}
		if body < len(toks) {
			stop := min(len(toks), body+4)
			switch toks[body].text {
			case "{":
				stop = closing(toks, body)
			case ":":
				stop = body + 1
				for stop < len(toks) && !(toks[stop].first && toks[stop].indent <= t.indent && t.first) && stop < body+60 {
					stop++
				}
			}
			depth := 0
			for _, x := range toks[body:min(stop, len(toks))] {
				if x.text == "{" && x.kind == tPunct {
					depth++
				} else if x.text == "}" && x.kind == tPunct {
					depth--
				}
				if depth <= 1 && t.text != "while" && x.kind == tIdent && exits[x.text] {
					c.guard = true
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// matchArm is true when "=>" sits outside every bracket.
func matchArm(toks []token) bool {
	depth := 0
	for _, t := range toks {
		if t.kind != tPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "=>":
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func key(toks []token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.text + " ")
	}
	return b.String()
}

var logicOps = map[string]bool{"==": true, "!=": true, "===": true, "!==": true, "<": true, ">": true, "<=": true, ">=": true,
	"&&": true, "||": true, "!": true, "?": true, "??": true, "?.": true, "and": true, "or": true, "not": true, "is": true, "in": true, "if": true}

// tests lists the words of every expression that decides something: what
// follows if and while, and anything with a comparison in it.
func tests(code []token) []map[string]bool {
	var out []map[string]bool
	cur, decides, depth := map[string]bool{}, false, 0
	flush := func() {
		if decides && len(cur) > 0 {
			out = append(out, cur)
		}
		cur, decides = map[string]bool{}, false
	}
	for i, t := range code {
		if t.kind == tPunct {
			switch t.text {
			case "(", "[":
				depth++
				continue
			case ")", "]":
				depth--
				continue
			case "{", "}", ";", "=", ":=", "=>":
				flush()
				depth = 0
				continue
			}
		}
		if t.kind == tIdent {
			switch t.text {
			case "if", "elif", "while", "unless", "assert", "guard", "case", "when":
				flush()
				depth = 0
				decides = t.text != "case" && t.text != "when"
				continue
			case "return", "const", "let", "var", "val":
				flush()
				depth = 0
				continue
			}
		}
		// A new line starts a new expression, unless the last one goes on.
		if t.first && depth <= 0 && i > 0 && !logicOps[t.text] && !logicOps[code[i-1].text] && t.text != "." {
			flush()
			depth = 0
		}
		if logicOps[t.text] && t.kind != tString {
			decides = true
		} else if t.kind != tPunct {
			cur[t.text] = true
		}
	}
	flush()
	return out
}

// keeps reports whether the new version still tests everything a condition
// was about, perhaps turned around or as part of another expression.
func (c *comparer) keeps(cond []token) bool {
	need := map[string]bool{}
	for _, t := range cond {
		if t.kind != tPunct && !logicOps[t.text] {
			need[t.text] = true
		}
	}
next:
	for _, have := range c.tested {
		for w := range need {
			if !have[w] {
				continue next
			}
		}
		return true
	}
	return len(need) == 0
}

var accessRE = regexp.MustCompile(`(?i)(\brole|[^a-z]roles?\b|is_?admin|admin\b|permi(t|ss)|\bauth|is_?auth|authori[sz]|authenti|\bowner|is_?owner|owner_?id|is_?allowed|forbid|privileg|tenant|csrf|signature|verif(y|ied)|valid_?(token|user|session)|login|logged_?in|\bacl\b|\bscopes?\b)`)

func (c *comparer) guards(o, p part) {
	was, now := conditions(o.toks), conditions(p.toks)
	have := map[string]int{}
	for _, x := range now {
		have[key(x.toks)]++
	}
	errsBefore, errsAfter := 0, 0
	// When a little code was cut and nothing put in its place, a check that
	// went is worth a word even if nothing else used what it tested.
	onlyCut := false
	hs, same := diff(o.toks, p.toks)
	if ok := same; ok && len(o.toks)-len(p.toks) < 60 {
		onlyCut = true
		for _, h := range hs {
			onlyCut = onlyCut && h.b0 == h.b1
		}
	}
	var gone []condition
	for _, x := range was {
		k := key(x.toks)
		if testsErr(x.toks) {
			errsBefore++
		}
		if have[k] > 0 {
			have[k]--
			continue
		}
		if !x.guard || isErrCheck(x.toks) {
			continue
		}
		if !c.keeps(x.toks) && !c.movedElsewhere(x.toks) && (onlyCut || usesAll(p.toks, x.toks) || accessRE.MatchString(show(x.toks, 90))) {
			gone = append(gone, x)
		}
	}
	// A new test of the same thing means that the check was changed.
	var fresh []condition
	for _, x := range now {
		if k := key(x.toks); have[k] > 0 {
			have[k]--
			fresh = append(fresh, x)
		}
	}
	for _, x := range gone {
		text := show(x.toks, 90)
		access := accessRE.MatchString(text)
		var by *condition
		for i := range fresh {
			if fresh[i].toks != nil && related(x.toks, fresh[i].toks) {
				by = &fresh[i]
				break
			}
		}
		switch {
		case by != nil && access:
			c.add("access", p, by.line, "an access check changed from `%s` to `%s`. Does it still stop the same people?", quote(text), quote(show(by.toks, 90)))
			by.toks = nil
		case by != nil:
			by.toks = nil
		case access:
			c.add("access", p, whereNow(o, p, hs, same, x), "an access check was removed: if %s. Who can get here now?", text)
		default:
			c.add("guard", p, whereNow(o, p, hs, same, x), "an early exit was removed: if %s. What happens now in that case?", text)
		}
	}
	// Go: an error that is still produced but no longer looked at.
	for _, x := range now {
		if testsErr(x.toks) {
			errsAfter++
		}
	}
	if lost := errsBefore - errsAfter; lost > 0 && assigns(p.toks, "err") > assigns(o.toks, "err")-lost && count(p.toks, "err") > 0 {
		c.add("errors", p, 0, "an error is no longer checked: %d checks of err before, %d now", errsBefore, errsAfter)
	}
}

// testsErr reports whether a condition stops on err, alone or with more
// terms, as in: err != nil && !errors.Is(err, fs.ErrNotExist).
func testsErr(toks []token) bool {
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].text == "err" && toks[i+1].text == "!=" && toks[i+2].text == "nil" {
			return true
		}
	}
	return false
}

// whereNow finds the line in the new version where a condition of the old
// one used to be, so that a finding points at the gap, not at the top of
// the function. It gives 0, the function's line, when there is no telling.
func whereNow(o, p part, hs []hunk, ok bool, x condition) int {
	if !ok || len(x.toks) == 0 || len(p.toks) == 0 {
		return 0
	}
	i := -1
	for j, t := range o.toks {
		if t.off == x.toks[0].off {
			i = j
			break
		}
	}
	if i < 0 {
		return 0
	}
	shift := 0
	for _, h := range hs {
		if i >= h.a0 && i < max(h.a1, h.a0+1) {
			return p.toks[min(h.b0, len(p.toks)-1)].line
		}
		if h.a1 <= i {
			shift += (h.b1 - h.b0) - (h.a1 - h.a0)
		}
	}
	return p.toks[max(0, min(i+shift, len(p.toks)-1))].line
}

func isErrCheck(toks []token) bool {
	return len(toks) == 3 && toks[0].text == "err" && toks[1].text == "!=" && toks[2].text == "nil"
}

func assigns(toks []token, name string) int {
	n := 0
	for i := range toks[:max(0, len(toks)-1)] {
		if toks[i].text == name && (toks[i+1].text == ":=" || toks[i+1].text == "=") {
			n++
		}
	}
	return n
}

// movedElsewhere reports whether the whole change holds a condition as often
// as before. Then it was moved, perhaps to a helper, and not removed.
func (c *comparer) movedElsewhere(cond []token) bool {
	return occurrences(c.all.curT, cond) >= occurrences(c.all.oldT, cond)
}

func occurrences(files map[string][]token, seq []token) int {
	n, k := 0, len(seq)
	for _, code := range files {
		for i := 0; i+k <= len(code); i++ {
			if code[i].text == seq[0].text && sameTokens(code[i:i+k], seq) {
				n++
				i += k - 1
			}
		}
	}
	return n
}

// roots lists the variables an expression starts from: a and c in a.b + c().
func roots(toks []token) []string {
	var out []string
	for i, t := range toks {
		if t.kind != tIdent || logicOps[t.text] || keywords["js"][t.text] || (i > 0 && (toks[i-1].text == "." || toks[i-1].text == "?.")) ||
			t.text == "nil" || t.text == "None" || t.text == "len" || t.text == "isinstance" {
			continue
		}
		out = append(out, t.text)
	}
	return out
}

// usesAll reports whether code still works with everything a condition was
// about. If not, the check went away together with what it protected.
func usesAll(code, cond []token) bool {
	for _, r := range roots(cond) {
		if count(code, r) == 0 {
			return false
		}
	}
	return true
}

// related is true when two conditions look at the same variable.
func related(a, b []token) bool {
	in := map[string]bool{}
	for _, r := range roots(a) {
		in[r] = true
	}
	for _, r := range roots(b) {
		if in[r] {
			return true
		}
	}
	return false
}

func quote(s string) string { return strings.ReplaceAll(s, "`", "'") }

// hunk is a run of tokens that differs: old[a0:a1] became new[b0:b1].
type hunk struct{ a0, a1, b0, b1 int }

// diff finds the changed runs, or reports false when the two versions are
// too large or too different for small changes to mean anything.
func diff(a, b []token) ([]hunk, bool) {
	lo := 0
	for lo < len(a) && lo < len(b) && a[lo].text == b[lo].text {
		lo++
	}
	ae, be := len(a), len(b)
	for ae > lo && be > lo && a[ae-1].text == b[be-1].text {
		ae--
		be--
	}
	n, m := ae-lo, be-lo
	if n*m > 4_000_000 {
		return nil, false
	}
	// Longest common subsequence of what is left.
	lcs := make([]uint16, (n+1)*(m+1))
	if n > 60000 || m > 60000 {
		return nil, false
	}
	at := func(i, j int) int { return i*(m+1) + j }
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[lo+i].text == b[lo+j].text {
				lcs[at(i, j)] = lcs[at(i+1, j+1)] + 1
			} else {
				lcs[at(i, j)] = max(lcs[at(i+1, j)], lcs[at(i, j+1)])
			}
		}
	}
	var hs []hunk
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && a[lo+i].text == b[lo+j].text {
			i++
			j++
			continue
		}
		h := hunk{a0: lo + i, b0: lo + j}
		for (i < n || j < m) && !(i < n && j < m && a[lo+i].text == b[lo+j].text) {
			if j >= m || (i < n && lcs[at(i+1, j)] >= lcs[at(i, j+1)]) {
				i++
			} else {
				j++
			}
		}
		h.a1, h.b1 = lo+i, lo+j
		hs = append(hs, h)
	}
	return hs, true
}

var flipKinds = []struct {
	kind, why string
	ops       map[string]bool
}{
	{"boundary", "Is the edge value meant to change sides?", opSet("< <= > >=")},
	{"logic", "Is the opposite result intended?", opSet("== != === !==")},
	{"logic", "Is it meant to need both, or either?", opSet("&& || and or")},
	{"logic", "Is the opposite value intended?", opSet("true false True False")},
}

func opSet(s string) map[string]bool { return keywordSet(s) }

// opposite rules out changes such as == to ===, which keep the meaning.
func opposite(a, b string) bool {
	return strings.HasPrefix(a, "!") != strings.HasPrefix(b, "!") || !strings.ContainsAny(a, "=") || !strings.ContainsAny(b, "=") ||
		strings.ContainsAny(a, "<>")
}

func (c *comparer) flips(o, p part) {
	hs, ok := diff(o.toks, p.toks)
	if !ok {
		return
	}
	size := 0
	for _, h := range hs {
		size += h.a1 - h.a0 + h.b1 - h.b0
	}
	if size > 60 { // rewritten: one operator says nothing on its own
		return
	}
	for k, h := range hs {
		// Turning a test around is safe when its branches swap too, and then
		// there are other changes close by.
		near := 0
		for j, x := range hs {
			if j != k && x.b0 < h.b1+40 && x.b1 > h.b0-40 {
				near += x.a1 - x.a0 + x.b1 - x.b0
			}
		}
		if h.a1-h.a0 == 1 && h.b1-h.b0 == 1 {
			was, is := o.toks[h.a0].text, p.toks[h.b0].text
			for _, f := range flipKinds {
				if f.ops[was] && f.ops[is] && opposite(was, is) && (f.kind == "boundary" || near <= 2) {
					c.add(f.kind, p, p.toks[h.b0].line, "%s is now %s. %s", around(o.toks, h.a0), around(p.toks, h.b0), f.why)
				}
			}
		}
		lone := func(toks []token, i, j int) bool {
			if j-i != 1 || (toks[i].text != "!" && toks[i].text != "not") || toks[i].kind == tString || i+1 >= len(toks) {
				return false
			}
			// TypeScript's x! says "not null", and touches what comes before.
			return i == 0 || toks[i].text == "not" || toks[i-1].end < toks[i].off || toks[i-1].text == "(" || toks[i-1].text == "!" || toks[i-1].text == "["
		}
		if h.b0 == h.b1 && h.a1-h.a0 == 1 && o.toks[h.a0].text == "await" && o.toks[h.a0].kind == tIdent && h.a0 > 0 &&
			(o.toks[h.a0-1].text != "return" || h.b0 < len(p.toks) && inTry(p.toks, p.toks[h.b0].text)) && !c.saidAwait(p.sym) {
			c.add("await", p, p.toks[min(h.b0, len(p.toks)-1)].line, "%s is no longer awaited. Its errors and its result can get lost.", around(p.toks, min(h.b0, len(p.toks)-1)))
		}
		if near > 2 {
			// see above
		} else if lone(o.toks, h.a0, h.a1) && h.b0 == h.b1 {
			c.add("logic", p, p.toks[min(h.b0, len(p.toks)-1)].line, "%s lost its \"not\". Is the opposite result intended?", around(o.toks, h.a0))
		} else if lone(p.toks, h.b0, h.b1) && h.a0 == h.a1 {
			c.add("logic", p, p.toks[h.b0].line, "%s gained a \"not\". Is the opposite result intended?", around(p.toks, h.b0))
		}
		c.lostTerm(o, p, h)
	}
}

func (c *comparer) saidAwait(sym string) bool {
	for _, e := range c.out {
		if e.Kind == "await" && e.Sym == sym {
			return true
		}
	}
	return false
}

// lostTerm notices "a && b" becoming "a".
func (c *comparer) lostTerm(o, p part, h hunk) {
	if h.b0 != h.b1 || h.a1-h.a0 < 2 || h.a1-h.a0 > 25 {
		return
	}
	gone := o.toks[h.a0:h.a1]
	ops := opSet("&& and || or")
	first, last := ops[gone[0].text], ops[gone[len(gone)-1].text]
	if !first && !last {
		return
	}
	term := gone[1:]
	if !first {
		term = gone[:len(gone)-1]
	}
	if !balanced(term) || !usesAll(p.toks, term) || c.keeps(term) || c.movedElsewhere(term) {
		return
	}
	kind := "guard"
	if accessRE.MatchString(show(term, 200)) {
		kind = "access"
	}
	c.add(kind, p, p.toks[min(h.b0, len(p.toks)-1)].line, "a condition no longer tests %s. What happens now in that case?", show(term, 80))
}

func balanced(toks []token) bool {
	depth := 0
	for _, t := range toks {
		if t.kind == tPunct && strings.Contains("([{", t.text) {
			depth++
		} else if t.kind == tPunct && strings.Contains(")]}", t.text) {
			if depth--; depth < 0 {
				return false
			}
		} else if depth == 0 && (t.text == "return" || t.text == ";") {
			return false
		}
	}
	return depth == 0
}

// around shows the expression on both sides of token i.
func around(toks []token, i int) string {
	stop := func(t token) bool {
		return t.kind == tPunct && strings.Contains(" ; { } , = := => && || ? ", " "+t.text+" ") || t.text == "return" || t.text == "if" || t.text == "and" || t.text == "or"
	}
	lo, depth := i, 0
	for lo > 0 && i-lo < 12 {
		t := toks[lo-1]
		if t.text == ")" || t.text == "]" {
			depth++
		} else if t.text == "(" || t.text == "[" {
			if depth == 0 {
				break
			}
			depth--
		} else if depth == 0 && stop(t) {
			break
		}
		lo--
	}
	hi := i + 1
	for depth = 0; hi < len(toks) && hi-i < 12; hi++ {
		t := toks[hi]
		if t.text == "(" || t.text == "[" {
			depth++
		} else if t.text == ")" || t.text == "]" {
			if depth == 0 {
				break
			}
			depth--
		} else if depth == 0 && (stop(t) || t.first && t.line > toks[hi-1].endLine) {
			break
		}
	}
	return "`" + strings.ReplaceAll(show(toks[lo:hi], 70), "`", "'") + "`"
}

// handler is a catch or except block.
type handler struct {
	what    []token // the errors it names
	line    int
	body    []token
	endLine int
}

var control = opSet("if while for switch catch return function await with elif throw raise new not and or in synchronized using lock")

func catches(toks []token) []handler {
	var out []handler
	for i, t := range toks {
		if t.kind != tIdent || (t.text != "catch" && t.text != "except") || (i > 0 && toks[i-1].text == ".") {
			continue
		}
		j := i + 1
		if t.text == "except" {
			for j < len(toks) && toks[j].text != ":" {
				j++
			}
			k := j + 1
			for k < len(toks) && !(toks[k].first && toks[k].indent <= t.indent) {
				k++
			}
			if j < len(toks) {
				out = append(out, handler{toks[i+1 : j], t.line, toks[j+1 : k], toks[k-1].endLine})
			}
			continue
		}
		for j < len(toks) && toks[j].text != "{" {
			if toks[j].text == "(" {
				j = closing(toks, j)
			}
			j++
		}
		if end := closing(toks, min(j, len(toks)-1)); j < len(toks) && end < len(toks) {
			out = append(out, handler{toks[i+1 : j], t.line, toks[j+1 : end], toks[end].line})
		}
	}
	return out
}

func isEmpty(body []token) bool {
	for _, t := range body {
		if t.text != "pass" && t.text != "." && t.text != "..." && t.text != ";" {
			return false
		}
	}
	return true
}

// explained is true when a comment sits in an empty block: someone thought
// about it.
func (c *comparer) explained(from, to int) bool {
	for _, x := range c.new.comments {
		if x.line >= from && x.endLine <= to {
			return true
		}
	}
	return false
}

func (c *comparer) emptyHandlers(o, p part) {
	old := 0
	for _, h := range catches(o.toks) {
		if isEmpty(h.body) {
			old++
		}
	}
	for _, h := range catches(p.toks) {
		if !isEmpty(h.body) {
			continue
		}
		if old > 0 {
			old--
			continue
		}
		// "Use it if it is installed" is what an empty handler is for, unless
		// it used to do something.
		if count(h.what, "ImportError", "ModuleNotFoundError", "StopIteration", "CancelledError", "InterruptedException") > 0 {
			did := false
			for _, x := range catches(o.toks) {
				did = did || !isEmpty(x.body) && sameTokens(x.what, h.what)
			}
			if !did {
				continue
			}
		}
		if !c.explained(h.line, h.endLine) {
			c.add("errors", p, h.line, "errors are caught and silently ignored. Who finds out when this fails?")
		}
	}
	for i := 0; i+5 < len(p.toks) && c.new.file.Lang == "go"; i++ {
		x := p.toks[i:]
		if x[0].text == "if" && isErrCheck(x[1:4]) && x[4].text == "{" && x[5].text == "}" &&
			count(o.toks, "if") < count(p.toks, "if") && !c.explained(x[0].line, x[5].line) {
			c.add("errors", p, x[0].line, "an error is checked and then ignored. Who finds out when this fails?")
		}
	}
}

func (c *comparer) handlers(o, p part) {
	a, b := catches(o.toks), catches(p.toks)
	if len(b) < len(a) && !chained(p.toks, "catch") {
		// Only worth saying if the code that could fail is still here.
		for i, t := range o.toks {
			if t.text != "try" || t.kind != tIdent {
				continue
			}
			for j := i + 1; j < len(o.toks)-1 && o.toks[j].text != "catch" && o.toks[j].text != "except"; j++ {
				if o.toks[j].kind == tIdent && !control[o.toks[j].text] && o.toks[j+1].text == "(" && calls(p.toks, o.toks[j].text) && !inTry(p.toks, o.toks[j].text) {
					c.add("errors", p, 0, "%s() can still fail, but the code that handled its errors was removed", o.toks[j].text)
					return
				}
			}
		}
	}
	rethrows := func(hs []handler) int {
		n := 0
		for _, h := range hs {
			if count(h.body, "throw", "raise") > 0 {
				n++
			}
		}
		return n
	}
	empty := false
	for _, h := range b {
		empty = empty || isEmpty(h.body)
	}
	if len(a) == len(b) && rethrows(b) < rethrows(a) && !empty {
		c.add("errors", p, b[0].line, "an error used to be passed on to the caller and now stops here. Does the caller still learn about it?")
	}
}

func chained(toks []token, name string) bool {
	for i := 1; i < len(toks); i++ {
		if toks[i].text == name && toks[i-1].text == "." {
			return true
		}
	}
	return false
}

func calls(toks []token, name string) bool {
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].text == name && toks[i].kind == tIdent && toks[i+1].text == "(" {
			return true
		}
	}
	return false
}

func inTry(toks []token, name string) bool {
	for i, t := range toks {
		if t.text == "try" && t.kind == tIdent {
			for j := i + 1; j < len(toks) && toks[j].text != "catch" && toks[j].text != "except" && toks[j].text != "finally"; j++ {
				if toks[j].text == name {
					return true
				}
			}
		}
	}
	return false
}

// awaits finds calls that used to be awaited and no longer are.
func (c *comparer) awaits(o, p part) {
	was := awaited(o.toks)
	if len(was) == 0 || count(p.toks, "all", "allSettled", "race", "gather", "WhenAll", "then") > count(o.toks, "all", "allSettled", "race", "gather", "WhenAll", "then") {
		return
	}
	now := awaited(p.toks)
	for i := 0; i+1 < len(p.toks); i++ {
		t := p.toks[i]
		if t.kind != tIdent || p.toks[i+1].text != "(" || was[t.text] <= now[t.text] {
			continue
		}
		start := i
		for start > 1 && (p.toks[start-1].text == "." || p.toks[start-1].text == "?.") {
			start -= 2
		}
		if start > 0 && p.toks[start-1].text == "await" {
			continue
		}
		if start > 0 && p.toks[start-1].text == "return" && !inTry(p.toks, t.text) {
			continue // the caller gets the promise and can await it
		}
		c.out = append(c.out, Edit{Kind: "await", Sym: p.sym, Line: t.line,
			Text: fmt.Sprintf("%s() is no longer awaited. Its errors and its result can get lost.", t.text)})
		was[t.text] = 0
	}
}

// floating finds new calls that start a statement in an async function and
// are not awaited. The caller checks which of them are asynchronous.
func (c *comparer) floating(o, p part) {
	switch c.new.file.Lang {
	case "js", "ts", "python", "csharp":
	default:
		return
	}
	if count(p.toks[:min(len(p.toks), 8)], "async") == 0 {
		return
	}
	for i := 1; i+1 < len(p.toks); i++ {
		t := p.toks[i]
		if t.kind != tIdent || p.toks[i+1].text != "(" {
			continue
		}
		start := i
		for start > 1 && p.toks[start-1].text == "." && p.toks[start-2].kind == tIdent {
			start -= 2
		}
		if start == 0 {
			continue
		}
		prev := p.toks[start-1]
		if !p.toks[start].first || !(prev.kind == tString || prev.kind == tNumber || prev.kind == tIdent && !keywords["js"][prev.text] ||
			prev.text == ";" || prev.text == "{" || prev.text == "}" || prev.text == ")" || prev.text == ":") {
			continue
		}
		end := closing(p.toks, i+1) + 1
		if end < len(p.toks) && p.toks[end].text != ";" && p.toks[end].text != "}" && !p.toks[end].first {
			continue
		}
		if end < len(p.toks) && p.toks[end].text == "." || calls(o.toks, t.text) {
			continue
		}
		c.out = append(c.out, Edit{Kind: "await", Sym: p.sym, Line: t.line, Async: t.text,
			Text: fmt.Sprintf("%s() is asynchronous but not awaited. Its errors get lost, and the next line runs before it is done.", t.text)})
	}
}

func awaited(toks []token) map[string]int {
	m := map[string]int{}
	for i, t := range toks {
		if t.text != "await" || t.kind != tIdent {
			continue
		}
		name := ""
		for j := i + 1; j < len(toks); j++ {
			if toks[j].kind == tIdent {
				name = toks[j].text
			} else if toks[j].text == "(" && name != "" {
				m[name]++
				break
			} else if toks[j].text != "." && toks[j].text != "?." {
				break
			}
		}
	}
	return m
}

// pairs lists what undoes what.
var pairs = map[string][]string{
	"close": {"open", "connect", "create", "openSync"}, "Close": {"Open", "OpenFile", "Create", "Dial", "Get", "Query", "QueryContext", "Do", "Connect"},
	"unlock": {"lock", "tryLock"}, "Unlock": {"Lock", "TryLock"}, "RUnlock": {"RLock"}, "release": {"acquire"}, "Release": {"Acquire"},
	"rollback": {"begin", "beginTransaction"}, "Rollback": {"Begin", "BeginTx"}, "clearInterval": {"setInterval"}, "clearTimeout": {"setTimeout"},
	"removeEventListener": {"addEventListener"}, "unsubscribe": {"subscribe"}, "cancel": {"WithCancel", "WithTimeout", "WithDeadline"},
	"Done": {"Add"}, "Stop": {"NewTicker", "NewTimer"}, "Dispose": {"Create"},
}

func (c *comparer) cleanup(o, p part) {
	for undo, starts := range pairs {
		if !calls(o.toks, undo) && !(undo == "cancel" && count(o.toks, undo) > 0) || count(p.toks, undo) > 0 {
			continue
		}
		if count(p.toks, "with", "using", "use") > count(o.toks, "with", "using", "use") {
			continue
		}
		for _, s := range starts {
			if calls(p.toks, s) && calls(o.toks, s) {
				c.add("cleanup", p, 0, "%s() is still called, but %s() was removed. What cleans up now?", s, undo)
				break
			}
		}
	}
}

// skipped flags tests that were switched off.
func (c *comparer) skipped(o, p part) {
	was, now := offSwitches(o.toks), offSwitches(p.toks)
	if len(now) > len(was) {
		t := now[len(now)-1]
		if t.text == "only" || t.text == "fit" || t.text == "fdescribe" {
			c.add("test", p, t.line, "only this test runs now: \"%s\" switches the others off", t.text)
		} else {
			c.add("test", p, t.line, "a test is skipped (%s). Is the behaviour it covers still checked?", t.text)
		}
	}
}

// runners are what a test's skip() is called on. stream.skip(3) is not one.
var runners = opSet("test it describe context suite mark pytest unittest t tb b s bench")

func offSwitches(toks []token) []token {
	var out []token
	for i, t := range toks {
		if t.kind != tIdent {
			continue
		}
		after := func(s string) bool { return i > 0 && toks[i-1].text == s }
		call := i+1 < len(toks) && toks[i+1].text == "("
		switch t.text {
		case "only", "skip", "Skip", "SkipNow", "Skipf", "todo":
			if after(".") && i > 1 && runners[toks[i-2].text] {
				out = append(out, t)
			}
		case "xit", "xtest", "xdescribe", "fit", "fdescribe":
			if call {
				out = append(out, t)
			}
		case "Ignore", "Disabled", "ignore":
			if after("@") || after("[") {
				out = append(out, t)
			}
		}
	}
	return out
}

// testNames lists tests by the name a person would recognise.
func testNames(s *source) map[string]int {
	m := map[string]int{}
	for i := 0; i+2 < len(s.toks); i++ {
		t := s.toks[i]
		if t.kind != tIdent || (t.text != "test" && t.text != "it" && t.text != "xit" && t.text != "xtest" && t.text != "fit") {
			continue
		}
		j := i + 1
		for j+2 < len(s.toks) && s.toks[j].text == "." { // test.skip, it.only
			j += 2
		}
		if j+1 < len(s.toks) && s.toks[j].text == "(" && s.toks[j+1].kind == tString {
			m[unquote(s.toks[j+1].text)] = t.line
		}
	}
	for i := range s.file.Symbols {
		y := &s.file.Symbols[i]
		if strings.HasPrefix(y.Name, "Test") || strings.HasPrefix(y.Name, "test") {
			if y.Kind == "func" || y.Kind == "method" {
				m[y.Name] = y.Line
			}
		}
	}
	return m
}

func asserts(toks []token) int {
	n := 0
	for i, t := range toks {
		if t.kind == tIdent && i+1 < len(toks) {
			low := strings.ToLower(t.text)
			if strings.HasPrefix(low, "assert") || low == "expect" || t.text == "require" && toks[i+1].text == "." || (low == "errorf" || low == "fatalf" || low == "fatal" || low == "error") && i > 0 && toks[i-1].text == "." {
				n++
			}
		}
	}
	return n
}

func (c *comparer) lostTests(path string, a, b *source) {
	was, now := testNames(a), testNames(b)
	var gone []string
	for n := range was {
		if _, ok := now[n]; ok {
			continue
		}
		elsewhere := false
		for other, code := range c.all.curT {
			for _, t := range code {
				if other == path {
					break
				}
				elsewhere = elsewhere || t.text == n || (t.kind == tString && unquote(t.text) == n)
			}
		}
		if !elsewhere {
			gone = append(gone, n)
		}
	}
	// As many new tests as lost ones means they were renamed or rewritten.
	if len(gone) > 0 && len(now) < len(was) {
		sort.Strings(gone)
		c.out = append(c.out, Edit{Kind: "test", Text: fmt.Sprintf("%d test(s) were removed: %s. Is that behaviour still covered?", len(gone), oneLine(strings.Join(gone, ", "), 160))})
	} else if len(gone) == 0 && b.toks != nil {
		if x, y := asserts(a.toks), asserts(b.toks); y < x {
			small := x-y < 3 || (x-y)*5 < x // a few of many is everyday work
			c.out = append(c.out, Edit{Kind: "test", Minor: small && y > 0 && x > 3, Text: fmt.Sprintf("the tests check less than before: %d assertions, now %d", x, y)})
		}
	}
}

// Compatible reports whether a function's new signature still fits every
// call that fitted the old one: say, a new optional parameter.
func (v *Versions) Compatible(path, sym string) bool {
	a, b := v.before(path), v.cur[path]
	if a == nil || b == nil {
		return false
	}
	o, n := a.parts()[sym], b.parts()[sym]
	if len(o) != 1 || len(n) != 1 {
		return false
	}
	x, ok := signature(a.file.Lang, o[0].toks)
	y, ok2 := signature(b.file.Lang, n[0].toks)
	if !ok || !ok2 || x.head != y.head || len(y.params) < len(x.params) {
		return false
	}
	if x.result != y.result && x.result != "" && a.file.Lang != "python" {
		return false
	}
	if x.result == "" && y.result != "" && a.file.Lang != "js" && a.file.Lang != "ts" && a.file.Lang != "python" {
		return false
	}
	for i, p := range y.params {
		if i >= len(x.params) {
			if !p.optional {
				return false
			}
			continue
		}
		q := x.params[i]
		if p.name != q.name || (q.typ != "" && p.typ != q.typ) || (q.optional && !p.optional) {
			return false
		}
	}
	return true
}

type param struct {
	name, typ string
	optional  bool
}

type sign struct {
	head, result string
	params       []param
}

func signature(l string, toks []token) (s sign, ok bool) {
	i := 0
	if l == "go" && len(toks) > 1 && toks[1].text == "(" {
		i = closing(toks, 1) + 1 // the receiver
	}
	start := i
	for i < len(toks) && toks[i].text != "(" {
		if i-start > 60 || toks[i].text == "{" {
			return s, false
		}
		i++
	}
	end := closing(toks, i)
	if end >= len(toks) {
		return s, false
	}
	for _, t := range toks[start:i] {
		if !opSet("final abstract override synchronized open inline")[t.text] { // callers never see these
			s.head += t.text + " "
		}
	}
	depth, from := 0, i+1
	for j := i + 1; j <= end; j++ {
		t := toks[j]
		if t.kind == tPunct && j < end {
			switch t.text {
			case "(", "[", "{", "<":
				depth++
			case ")", "]", "}", ">":
				depth--
			}
		}
		if j == end || (depth == 0 && t.text == "," && t.kind == tPunct) {
			if j > from {
				s.params = append(s.params, newParam(l, toks[from:j]))
			}
			from = j + 1
		}
	}
	for j := end + 1; j < len(toks); j++ {
		t := toks[j].text
		if t == "{" || t == "=>" || t == ";" || (t == ":" && l == "python") || (t == "=" && l == "kotlin") {
			if t == "{" && s.result == ": " { // a type written out in braces
				return s, false
			}
			return s, true
		}
		if len(s.result) > 400 {
			break
		}
		s.result += t + " "
	}
	return s, true
}

func newParam(l string, toks []token) param {
	p := param{}
	depth := 0
	colon, equals := -1, len(toks)
	for i, t := range toks {
		if t.kind != tPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ":":
			if depth == 0 && colon < 0 {
				colon = i
			}
		case "=":
			if depth == 0 && equals == len(toks) {
				equals = i
			}
		case "...", "*", "**":
			p.optional = p.optional || l != "go" && i == 0 || t.text == "..."
		case "/":
			p.optional = true
		}
	}
	p.optional = p.optional || equals < len(toks)
	if colon < 0 || colon > equals {
		p.name = key(toks[:equals])
		return p
	}
	name := toks[:colon]
	if n := len(name); n > 1 && name[n-1].text == "?" {
		p.optional, name = true, name[:n-1]
	}
	p.name, p.typ = key(name), key(toks[colon+1:equals])
	return p
}
