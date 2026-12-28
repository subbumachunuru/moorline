package lang

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Question is a corner case that a piece of code should have an answer for.
// It is not a finding: the code may already be right.
type Question struct {
	Sym  string
	Line int
	Text string
}

// maxQuestionSize skips files too large to be written by hand.
const maxQuestionSize = 1 << 20

// Questions reads a file and asks about the corner cases its code can meet.
// want picks the lines to ask about; nil means all of them.
func Questions(path string, src []byte, want func(line int) bool) []Question {
	if l := Detect(path); l == "" || l == "text" || IsTest(path) || len(src) > maxQuestionSize {
		return nil
	}
	s := read(path, src)
	if want == nil {
		want = func(int) bool { return true }
	}
	var out []Question
	parts := s.parts()
	seen := map[string]bool{}
	for _, q := range append(qualsInOrder(s.file), "") {
		if seen[q] {
			continue
		}
		seen[q] = true
		for _, p := range parts[q] {
			a := &asker{p: p, body: p.toks, lang: s.file.Lang, want: want, said: map[string]bool{}}
			kind := ""
			for i := range s.file.Symbols {
				if y := &s.file.Symbols[i]; y.Qual() == q && y.Line == p.line {
					kind = y.Kind
				}
			}
			for i, t := range p.toks { // the parameter list tests nothing
				if kind != "func" && kind != "method" {
					break
				}
				if t.text == "(" && t.kind == tPunct {
					if s.file.Lang == "go" && i == 1 { // a method's receiver comes first
						continue
					}
					a.body = p.toks[min(closing(p.toks, i)+1, len(p.toks)):]
					break
				}
			}
			a.run()
			for i := range s.file.Symbols {
				if y := &s.file.Symbols[i]; y.Qual() == q && y.Line == p.line {
					a.params(y)
				}
			}
			out = append(out, a.out...)
		}
	}
	return out
}

type asker struct {
	p    part
	body []token // p without its parameters
	lang string
	want func(int) bool
	said map[string]bool
	out  []Question

	conds     []condition // the body's conditions, read once
	condsRead bool
	known     map[string]bool // guarded's answers
}

// open reports whether a question on a topic could still be asked at a
// line, so that the costly checks run only when the answer matters.
func (a *asker) open(topic string, line int) bool {
	return !a.said[topic] && a.want(line)
}

func (a *asker) ask(topic string, line int, format string, v ...any) {
	if a.said[topic] || !a.want(line) {
		return
	}
	a.said[topic] = true // one question per topic is enough to make the point
	a.out = append(a.out, Question{a.p.sym, line, fmt.Sprintf(format, v...)})
}

var (
	sqlRE     = regexp.MustCompile(`(?i)\b(select\s.+\sfrom|insert\s+into|update\s+\S+\s+set|delete\s+from)\b`)
	moneyRE   = regexp.MustCompile(`(?i)(price|amount|total|cents|balance|cost|fee|tax|discount)`)
	writeRE   = regexp.MustCompile(`^(save|insert|update|delete|create|upsert|remove|destroy|Save|Insert|Update|Delete|Create|Upsert|ExecContext|insertOne|updateOne|deleteOne|insertMany|updateMany|deleteMany|bulkWrite|charge|refund|transfer)$`)
	requestRE = regexp.MustCompile(`^(fetch|axios|urlopen)$`)
	dateRE    = regexp.MustCompile(`^(setDate|setMonth|setHours|getTimezoneOffset|AddDate|timedelta|plusDays|plusMonths|AddDays|AddMonths|strftime|toLocaleDateString)$`)
)

// guarded reports whether the code tests a name anywhere.
func (a *asker) guarded(name string) bool {
	if v, ok := a.known[name]; ok {
		return v
	}
	if a.known == nil {
		a.known = map[string]bool{}
	}
	v := a.isGuarded(name)
	a.known[name] = v
	return v
}

func (a *asker) isGuarded(name string) bool {
	if !a.condsRead {
		a.conds, a.condsRead = conditions(a.body), true
	}
	for _, c := range a.conds {
		if count(c.toks, name) > 0 {
			return true
		}
	}
	for i, t := range a.body { // a ? b : c, a && b, a || b, max(1, a)
		if t.text == name && i+1 < len(a.body) {
			for _, j := range []int{i + 1, i + 2, i + 3} {
				if j < len(a.body) && (a.body[j].text == "?" || a.body[j].text == "||" || a.body[j].text == "&&" || a.body[j].text == "??" || a.body[j].text == "or") {
					return true
				}
			}
			if i > 1 && a.body[i-1].text == "," && (count(a.body[max(0, i-5):i], "max", "Max", "coerceAtLeast") > 0) {
				return true
			}
		}
	}
	return false
}

// before reads the dotted name that ends at token i.
func before(toks []token, i int) (from int, name string) {
	if i < 0 || toks[i].kind != tIdent {
		return i, ""
	}
	from = i
	for from >= 2 && (toks[from-1].text == "." || toks[from-1].text == "?.") && toks[from-2].kind == tIdent {
		from -= 2
	}
	return from, show(toks[from:i+1], 60)
}

func (a *asker) run() {
	toks := a.p.toks
	ends := closings(toks)
	closing := func(i int) int { return ends[min(i, len(toks))] }
	at := func(i int) token {
		if i >= 0 && i < len(toks) {
			return toks[i]
		}
		return token{kind: tPunct}
	}
	writes := map[string]bool{}
	var lastWrite token
	var loops [][2]int
	for i, t := range toks {
		if t.kind != tIdent || (t.text != "for" && t.text != "while" && t.text != "forEach" && t.text != "map") {
			continue
		}
		j := i + 1
		if at(j).text == "(" && (t.text == "forEach" || t.text == "map") {
			loops = append(loops, [2]int{j, closing(j)})
			continue
		}
		for j < len(toks) && toks[j].text != "{" && !(toks[j].text == ":" && a.lang == "python") {
			if toks[j].text == "(" {
				j = closing(j)
			}
			j++
		}
		end := closing(j)
		if a.lang == "python" {
			end = j + 1
			for end < len(toks) && !(toks[end].first && toks[end].indent <= t.indent) {
				end++
			}
		}
		if t.text != "map" {
			loops = append(loops, [2]int{j, end})
		}
	}
	inLoop := func(i int) bool {
		for _, l := range loops {
			if i > l[0] && i < l[1] {
				return true
			}
		}
		return false
	}

	for i, t := range toks {
		next, prev := at(i+1), at(i-1)
		call := next.text == "(" && next.kind == tPunct
		switch {
		case t.kind == tString:
			if sqlRE.MatchString(t.text) {
				joined := next.text == "+" || prev.text == "+" || next.text == "%" || (a.lang == "python" && strings.Contains(t.text, "{") && (prev.text == "f" || strings.HasPrefix(t.text, "f"))) ||
					(strings.HasPrefix(t.text, "`") && !strings.HasSuffix(t.text, "`") && !strings.HasPrefix(prev.text, "sql"))
				if joined {
					a.ask("sql", t.line, "This query is built from pieces. Can anything a user typed reach it?")
				}
			}
		case t.kind == tPunct && (t.text == "/" || t.text == "%") && i > 0:
			_, left := before(toks, i-1)
			if next.kind != tIdent || prev.kind == tString || next.kind == tString || (prev.kind == tPunct && prev.text != ")" && prev.text != "]") ||
				strings.Contains(strings.ToLower(left), "path") || strings.Contains(strings.ToLower(left), "dir") || strings.Contains(strings.ToLower(left), "root") {
				continue
			}
			end := i + 1
			for at(end+1).text == "." && at(end+2).kind == tIdent {
				end += 2
			}
			if at(end+1).text == "(" && at(end).text != "len" && at(end).text != "float64" {
				continue // a call, so there is no telling
			}
			name := show(toks[i+1:end+1], 60)
			if at(end).text == "len" || at(end).text == "float64" {
				stop := closing(end + 1)
				name = show(toks[i+1:min(stop+1, len(toks))], 60)
				end = max(i+1, stop-1)
			}
			if c := at(end); c.kind == tIdent && !allCaps(c.text) && a.open("zero", t.line) && !a.guarded(c.text) {
				a.ask("zero", t.line, "Divides by `%s`. What if it is zero?", name)
			}
		case t.text == "[" && t.kind == tPunct && prev.kind == tIdent && !keywords["js"][prev.text]:
			first := next.text == "0" && at(i+2).text == "]"
			last := next.text == "-" && at(i+2).text == "1" || next.kind == tIdent && count(toks[i:min(len(toks), i+10)], "length", "len") > 0 && at(closing(i)-1).text == "1"
			if _, name := before(toks, i-1); (first || last) && a.open("empty", t.line) && !a.guarded(prev.text) && name != "args" {
				which := map[bool]string{true: "first", false: "last"}[first]
				a.ask("empty", t.line, "Takes the %s item of `%s`. What if there are none?", which, name)
			}
		case t.kind != tIdent:
		case call && (t.text == "find" || t.text == "querySelector" || t.text == "getElementById") && prev.text == ".":
			if end := closing(i + 1); at(end+1).text == "." && at(end+2).kind == tIdent && a.lang != "go" {
				a.ask("missing", t.line, "Uses the result of %s() right away. What if nothing is found?", t.text)
			}
		case call && (t.text == "unwrap" || t.text == "first" || t.text == "orElseThrow") && prev.text == "." && (t.text != "first" || a.lang == "kotlin"):
			a.ask("missing", t.line, "%s() stops the program when there is no value. Can that happen?", t.text)
		case call && (t.text == "parse" && prev.text == "." && at(i-2).text == "JSON" || t.text == "loads" && prev.text == "." && at(i-2).text == "json"):
			if !inTry(toks, t.text) {
				a.ask("parse", t.line, "Parses JSON with nothing around it to handle bad input. What if the text is not valid?")
			}
		case call && (t.text == "parseInt" || t.text == "parseFloat" || t.text == "Number") && a.lang != "java":
			if count(toks, "isNaN", "isFinite", "isInteger") == 0 {
				a.ask("number", t.line, "%s() gives NaN for text that is not a number. Where does that go?", t.text)
			}
		case call && (t.text == "eval" || t.text == "exec" && a.lang == "python" && prev.text != ".") || t.text == "innerHTML" || t.text == "dangerouslySetInnerHTML":
			a.ask("inject", t.line, "%s runs or renders whatever it is given. Can anything a user typed reach it?", t.text)
		case call && requestRE.MatchString(t.text) && prev.text != "." || call && (t.text == "get" || t.text == "post" || t.text == "put") && (at(i-2).text == "requests" || at(i-2).text == "axios" || at(i-2).text == "http") && prev.text == ".",
			call && (t.text == "Get" || t.text == "Post") && at(i-2).text == "http" && a.lang == "go":
			if count(toks, "timeout", "Timeout", "signal", "AbortController", "WithTimeout", "WithDeadline") == 0 {
				a.ask("timeout", t.line, "Calls another service with no time limit in sight. What if it is slow, down, or answers with an error?")
			}
		case call && dateRE.MatchString(t.text):
			a.ask("date", t.line, "Does arithmetic on dates (%s). What about month ends, leap days, clock changes and other time zones?", t.text)
		case t.text == "await" && inLoop(i):
			a.ask("loop", t.line, "Waits inside a loop. What if there are thousands of items, or one fails halfway?")
		case t.text == "go" && a.lang == "go" && (next.text == "func" || at(i+2).text == "(" || at(i+2).text == "."):
			a.ask("goroutine", t.line, "Starts a goroutine. Who waits for it, who stops it, and what does it share?")
		}
		if t.kind == tIdent && call && prev.text == "." && writeRE.MatchString(t.text) && at(i-2).text != "Object" && at(i-2).text != "Set" && at(i-2).text != "document" {
			_, name := before(toks, i)
			if !writes[name] && a.want(t.line) {
				writes[name], lastWrite = true, t
			}
		}
		if t.kind == tNumber && strings.HasPrefix(t.text, "0") && len(t.text) == 1 && at(i+1).text == "." && at(i-1).text == "*" || t.text == "toFixed" {
			if near := show(toks[max(0, i-6):min(len(toks), i+4)], 120); moneyRE.MatchString(near) {
				a.ask("money", t.line, "Multiplies or rounds an amount of money as a decimal. Do the parts still add up to the whole?")
			}
		}
	}
	if len(writes) >= 2 && count(toks, "transaction", "Transaction", "tx", "begin", "Begin", "atomic", "withTransaction", "BeginTx", "Transactional") == 0 {
		a.ask("partial", lastWrite.line, "Writes in more than one step (%s). What is left behind if a later step fails, or this runs twice?", strings.Join(sorted(writes), ", "))
	}
}

func sorted(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func allCaps(s string) bool { return strings.ToUpper(s) == s && len(s) > 1 }

var optionalRE = regexp.MustCompile(`(\w+)\s*(?:\?\s*:|:\s*[\w.<>\[\]]+\?|:[^,()]*\|\s*(?:null|undefined|None)\b|:\s*(?:t\.|typing\.)?Optional\b)`)

// params asks about inputs that may be absent and are never tested.
func (a *asker) params(s *Symbol) {
	if s.Kind != "func" && s.Kind != "method" {
		return
	}
	open := strings.IndexByte(s.Sig, '(')
	if open < 0 || !a.want(s.Line) && !a.anyWanted() {
		return
	}
	for _, m := range optionalRE.FindAllStringSubmatch(s.Sig[open:], 6) {
		name := m[1]
		if a.said["absent"] || count(a.p.toks, name) < 2 || a.guarded(name) {
			continue
		}
		used := false
		for i, t := range a.p.toks { // only a plain x.y or x[y] can fail
			used = used || t.text == name && i+1 < len(a.p.toks) && (a.p.toks[i+1].text == "." || a.p.toks[i+1].text == "[")
		}
		if used {
			a.said["absent"] = true
			a.out = append(a.out, Question{a.p.sym, s.Line, fmt.Sprintf("`%s` may be absent, and nothing here tests for that. What happens then?", name)})
		}
	}
}

func (a *asker) anyWanted() bool {
	for _, t := range a.p.toks {
		if a.want(t.line) {
			return true
		}
	}
	return false
}

// Handled lists the corner cases a function already tests for.
func Handled(path string, src []byte, sym string) []string {
	var out []string
	for _, p := range read(path, src).parts()[sym] {
		for _, c := range conditions(p.toks) {
			if c.guard && !isErrCheck(c.toks) {
				out = append(out, show(c.toks, 70))
			}
		}
	}
	return out
}

// Strings lists the string literals each definition uses, without quotes.
func Strings(path string, src []byte) map[string]map[string]int {
	s := read(path, src)
	out := map[string]map[string]int{}
	for i := range s.file.Symbols {
		m := map[string]int{}
		for _, t := range s.toks[s.spans[i][0]:s.spans[i][1]] {
			if t.kind == tString {
				m[unquote(t.text)] = t.line
			}
		}
		out[s.file.Symbols[i].Qual()] = m
	}
	m := map[string]int{}
	for _, t := range s.loose {
		if t.kind == tString {
			m[unquote(t.text)] = t.line
		}
	}
	out[""] = m
	return out
}
