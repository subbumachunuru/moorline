package lang

import (
	"path"
	"strings"
)

var syntaxes = map[string]syntax{
	"js":     {line: []string{"//"}, block: true, quotes: `"'`, template: true, regex: true, dollarIdents: true},
	"ts":     {line: []string{"//"}, block: true, quotes: `"'`, template: true, regex: true, dollarIdents: true},
	"python": {line: []string{"#"}, quotes: `"'`, triple: true},
	"java":   {line: []string{"//"}, block: true, quotes: `"'`, triple: true},
	"kotlin": {line: []string{"//"}, block: true, nestedBlock: true, quotes: `"'`, triple: true},
	"csharp": {line: []string{"//"}, block: true, quotes: `"'`, verbatim: true},
	"rust":   {line: []string{"//"}, block: true, nestedBlock: true, quotes: `"`, lifetimes: true},
}

var keywords = map[string]map[string]bool{
	"js": keywordSet(`if else for while do switch case break continue return function class extends const let var new
		this super import export from default async await yield try catch finally throw typeof instanceof in of delete void
		null undefined true false static get set interface type enum implements private public protected readonly abstract
		declare namespace as is keyof infer string number boolean any unknown never object`),
	"python": keywordSet(`and as assert async await break class continue def del elif else except finally for from global
		if import in is lambda nonlocal not or pass raise return try while with yield None True False self cls print len
		str int float bool list dict set tuple range super isinstance`),
	"java": keywordSet(`abstract boolean break byte case catch char class const continue default do double else enum
		extends final finally float for if implements import instanceof int interface long native new package private
		protected public return short static strictfp super switch synchronized this throw throws transient try void
		volatile while true false null var record sealed permits yield String Override`),
	"kotlin": keywordSet(`as break class continue do else false for fun if in interface is null object package return
		super this throw true try typealias val var when while by catch constructor finally get import init set where
		abstract companion const data enum final inline internal lateinit open operator out override private protected
		public sealed suspend it String Int Long Boolean Unit Any`),
	"csharp": keywordSet(`abstract as base bool break byte case catch char checked class const continue decimal default
		delegate do double else enum event explicit extern false finally fixed float for foreach goto if implicit in int
		interface internal is lock long namespace new null object operator out override params private protected public
		readonly ref return sbyte sealed short sizeof stackalloc static string struct switch this throw true try typeof
		uint ulong unchecked unsafe ushort using virtual void volatile while var async await record get set value where
		yield nameof init required partial`),
	"rust": keywordSet(`as async await break const continue crate dyn else enum extern false fn for if impl in let loop
		match mod move mut pub ref return self Self static struct super trait true type unsafe use where while Some None
		Ok Err Option Result String Vec Box str i32 i64 u8 u32 u64 usize bool f64`),
}

// walker finds definitions in the token stream of a brace or indentation
// language. It works on balanced tokens rather than lines, so odd formatting
// does not confuse it.
type walker struct {
	f        *File
	src      string
	lang     string
	toks     []token
	match    []int // index of the closing bracket, for opening ones
	comments []comment
	claimed  []bool // tokens that belong to a symbol
	kw       map[string]bool
	spans    [][2]int // token range of each symbol, in step with f.Symbols
	depth    int      // how many types enclose the current one
}

// maxDepth stops pathological files from nesting types without end.
const maxDepth = 12

// maxHeader is the most tokens to look through for a definition's body, so
// that a file full of unfinished headers still parses in linear time.
const maxHeader = 2000

func parseGeneric(s *source) {
	f, src := s.file, s.text
	toks, comments := lex(src, syntaxes[f.Lang])
	lang := f.Lang
	if lang == "ts" {
		lang = "js"
	}
	w := &walker{f: f, src: src, lang: lang, toks: toks, comments: comments,
		match: matchBrackets(toks), claimed: make([]bool, len(toks)), kw: keywords[lang]}
	w.imports()
	if lang == "python" {
		w.python(0, len(toks), "")
	} else {
		w.block(0, len(toks), "", false)
	}
	w.claimImports()
	var loose []token
	for i, t := range toks {
		if !w.claimed[i] {
			loose = append(loose, t)
		}
	}
	f.Refs = typeRefs(collectRefs(loose, "", w.kw), w.types(toks))
	// What a whole file agrees on, such as the type of a field, fills in for
	// names a symbol does not declare itself.
	whole := w.types(toks)
	for i := range f.Symbols {
		typeRefs(f.Symbols[i].Refs, whole)
	}
	s.toks, s.comments, s.spans, s.loose = toks, comments, w.spans, loose
}

func matchBrackets(toks []token) []int {
	m := make([]int, len(toks))
	for i := range m {
		m[i] = len(toks) // unclosed brackets run to the end
	}
	var stack []int
	pair := map[string]string{")": "(", "]": "[", "}": "{"}
	for i, t := range toks {
		if t.kind != tPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			stack = append(stack, i)
		case ")", "]", "}":
			for k := len(stack) - 1; k >= 0; k-- {
				if toks[stack[k]].text == pair[t.text] {
					m[stack[k]] = i
					stack = stack[:k]
					break
				}
			}
		}
	}
	return m
}

func (w *walker) text(i int) string {
	if i < 0 || i >= len(w.toks) || w.toks[i].kind == tString {
		return ""
	}
	return w.toks[i].text
}

func (w *walker) ident(i int) bool {
	return i >= 0 && i < len(w.toks) && w.toks[i].kind == tIdent
}

// skip returns the index after token i, jumping over a bracketed group.
func (w *walker) skip(i int) int {
	switch w.text(i) {
	case "(", "[", "{":
		return min(w.match[i]+1, len(w.toks))
	}
	return i + 1
}

// skipAngles jumps over <...> type parameters.
func (w *walker) skipAngles(i int) int {
	if w.text(i) != "<" {
		return i
	}
	depth := 0
	for j := i; j < len(w.toks) && j < i+200; {
		switch w.text(j) {
		case "<":
			depth++
		case ">":
			if depth--; depth == 0 {
				return j + 1
			}
		case ";":
			return i
		}
		j = w.skip(j)
	}
	return i
}

// add records the symbol spanning tokens [from, to), whose signature ends
// before token sigEnd. inner lists member ranges left out of its hash.
func (w *walker) add(kind, name, owner string, from, sigEnd, to int, wholeSig bool, inner [][2]int) {
	to = min(to, len(w.toks))
	sigEnd = min(sigEnd, to)
	if from >= to {
		return
	}
	if sigEnd <= from {
		sigEnd = from + 1
	}
	var own []token
	k := 0
	for i := from; i < to; i++ {
		for k < len(inner) && i >= inner[k][1] {
			k++
		}
		if k < len(inner) && i >= inner[k][0] {
			i = inner[k][1] - 1
			continue
		}
		if w.trailingComma(i) {
			continue
		}
		own = append(own, w.toks[i])
	}
	sigToks := make([]token, 0, sigEnd-from)
	for i := from; i < sigEnd; i++ {
		if !w.trailingComma(i) {
			sigToks = append(sigToks, w.toks[i])
		}
	}
	s := Symbol{
		Name: name, Owner: owner, Kind: kind,
		Line: w.toks[from].line, End: w.toks[to-1].endLine,
		Sig:      oneLine(w.src[w.toks[from].off:w.toks[sigEnd-1].end], 200),
		Doc:      docBefore(w.comments, w.toks[from].line),
		SigHash:  hashTokens(sigToks),
		BodyHash: hashTokens(own),
		Refs:     typeRefs(collectRefs(own, name, w.kw), w.types(own)),
		Shape:    shape(own, name),
	}
	if w.lang == "python" && w.text(from) == "@" { // show the def, not its decorators
		for i := from; i < sigEnd; i++ {
			if t := w.text(i); w.toks[i].first && (t == "def" || t == "class" || t == "async") {
				s.Sig = oneLine(w.src[w.toks[i].off:w.toks[sigEnd-1].end], 200)
				break
			}
		}
	}
	if kind == "var" {
		s.Sig = oneLine(w.src[w.toks[from].off:w.toks[to-1].end], 100)
	}
	if kind == "type" || kind == "class" {
		s.Members = w.members(own, sigEnd-from)
	}
	if wholeSig {
		s.SigHash = s.BodyHash
	}
	w.f.Symbols = append(w.f.Symbols, s)
	w.spans = append(w.spans, [2]int{from, to})
	for i := from; i < to; i++ {
		w.claimed[i] = true
	}
}

// members lists a type's fields or allowed values. own is the type's tokens
// without its methods, and head is how many of them come before the body.
func (w *walker) members(own []token, head int) []string {
	var out []string
	add := func(t token) {
		if (t.kind == tIdent && !w.kw[t.text] && !modifiers[t.text]) || t.kind == tString {
			out = append(out, t.text)
		}
	}
	at := func(i int) token {
		if i >= 0 && i < len(own) {
			return own[i]
		}
		return token{kind: tPunct}
	}
	// A union of strings: type Status = 'open' | 'paid'.
	union := len(own) > head
	for _, t := range own[min(head, len(own)):] {
		if t.kind != tString && t.text != "|" && t.text != "=" && t.text != ";" {
			union = false
		}
	}
	isEnum := false
	for _, t := range own[:min(head+2, len(own))] {
		isEnum = isEnum || t.text == "enum" || t.text == "Enum" || t.text == "StrEnum" || t.text == "IntEnum"
	}
	depth := 0
	for i := min(head, len(own)); i < len(own); i++ {
		t := own[i]
		switch t.text {
		case "{", "(", "[":
			if t.kind == tPunct {
				depth++
			}
			continue
		case "}", ")", "]":
			if t.kind == tPunct {
				depth--
			}
			continue
		}
		if union {
			if t.kind == tString {
				add(t)
			}
			continue
		}
		next, prev := at(i+1), at(i-1)
		colon := next.text == ":" && next.kind == tPunct
		switch {
		case w.lang == "python":
			if t.first && (colon || (next.text == "=" && next.kind == tPunct)) && depth == 0 {
				add(t)
			}
		case depth != 1:
		case isEnum:
			if prev.text == "{" || prev.text == "," || prev.text == "]" {
				add(t)
			}
		case w.lang == "java" || w.lang == "csharp":
			if (next.text == ";" || next.text == "=" || next.text == "{") && prev.text != "." && i > head+1 {
				add(t)
			}
		default:
			if colon || (next.text == "?" && at(i+2).text == ":") {
				add(t)
			}
		}
	}
	if w.lang == "kotlin" || w.lang == "java" { // class Order(val id: String), record Order(String id)
		for i := 0; i < min(head, len(own)); i++ {
			if (at(i).text == "val" || at(i).text == "var") && at(i+2).text == ":" {
				add(at(i + 1))
			}
		}
	}
	return out
}

// types reads declared types from tokens: "name: Type", "Type name", and
// "name = Type(" or "name = new Type(".
func (w *walker) types(toks []token) map[string]string {
	m := typeMap{}
	at := func(i int) token {
		if i < len(toks) {
			return toks[i]
		}
		return token{kind: tPunct}
	}
	isType := func(t token) bool {
		return t.kind == tIdent && !w.kw[t.text] && t.text[0] >= 'A' && t.text[0] <= 'Z'
	}
	for i, t := range toks {
		if t.kind != tIdent || w.kw[t.text] {
			continue
		}
		if i > 0 && toks[i-1].text == "." {
			continue
		}
		next := at(i + 1)
		switch {
		case next.text == ":" && next.kind == tPunct && w.lang != "java" && w.lang != "csharp":
			j := i + 2
			for at(j).text == "&" || at(j).text == "mut" || at(j).text == "dyn" {
				j++
			}
			if isType(at(j)) && at(j+1).text != "." {
				m.add(t.text, at(j).text)
			}
		case next.text == "=" && next.kind == tPunct:
			j := i + 2
			isNew := at(j).text == "new"
			if isNew {
				j++
			}
			if isType(at(j)) && at(j+1).text == "(" && (isNew || w.lang == "python" || w.lang == "kotlin") {
				m.add(t.text, at(j).text)
			}
		case (w.lang == "java" || w.lang == "csharp") && isType(t) && next.kind == tIdent && !w.kw[next.text]:
			if a := at(i + 2).text; a == ";" || a == "=" || a == "," || a == ")" || a == ":" {
				m.add(next.text, t.text)
			}
		}
	}
	return m
}

func (w *walker) trailingComma(i int) bool {
	if w.text(i) != "," {
		return false
	}
	switch w.text(i + 1) {
	case ")", "]", "}":
		return true
	}
	return false
}

// statementEnd finds where an expression that starts at i stops when the
// language does not require semicolons.
func (w *walker) statementEnd(i, end int) int {
	for j := i; j < end; {
		if t := w.text(j); t == ";" {
			return j + 1
		}
		if j > i && w.toks[j].first && !continues(w.text(j)) && !expectsMore(w.toks[j-1]) {
			return j
		}
		if t := w.text(j); t == "}" || t == ")" {
			return j
		}
		j = w.skip(j)
	}
	return end
}

func continues(t string) bool {
	if t == "" {
		return false
	}
	return strings.Contains(" . ? : => -> + - * / | & && || = == , ) ] } ?: < > % as in is and or extends implements ", " "+t+" ")
}

func expectsMore(t token) bool {
	if t.kind == tString || t.kind == tNumber {
		return false
	}
	return strings.Contains(" . ? : => -> + - * / | & = , ( [ < % ! return new await extends implements ", " "+t.text+" ")
}

var modifiers = keywordSet(`export default declare async public private protected static final abstract override
	readonly sealed open internal suspend inline data inner operator tailrec external lateinit const pub unsafe
	extern partial virtual new native synchronized transient volatile strictfp default required infix annotation
	value fileprivate get set accessor actual expect crate`)

// block reads the definitions directly inside tokens [i, end). member is
// true inside a class or similar body.
func (w *walker) block(i, end int, owner string, member bool) {
	start := i
	for i < end {
		t := w.text(i)
		switch {
		case t == ";" || t == "," || t == "}" || t == ")":
			i++
			start = i
			continue
		case t == "@": // annotation or decorator
			i++
			for w.ident(i) {
				i++
				if w.text(i) != "." {
					break
				}
				i++
			}
			if w.text(i) == "(" {
				i = w.skip(i)
			}
			start = i
			continue
		case t == "#" && w.lang == "rust":
			i++
			if w.text(i) == "!" {
				i++
			}
			i = w.skip(i)
			start = i
			continue
		case t == "[" && w.lang == "csharp" && i == start:
			i = w.skip(i)
			start = i
			continue
		}
		if next := w.definition(start, i, end, owner, member); next > i {
			i = next
			start = i
			continue
		}
		if w.ident(i) && modifiers[t] {
			if t == "pub" && w.text(i+1) == "(" {
				i++
			}
			i = w.skip(i)
			continue
		}
		if t == "{" {
			i = w.skip(i)
			start = i
			continue
		}
		next := w.skip(i)
		if w.lang != "java" && w.lang != "csharp" && next < end && w.toks[next].first &&
			!continues(w.text(next)) && !expectsMore(w.toks[next-1]) {
			start = next
		}
		i = next
	}
}

// definition tries to read one definition at token i, whose statement began
// at start. It returns the index after it, or i when there is none.
func (w *walker) definition(start, i, end int, owner string, member bool) int {
	if !w.ident(i) && !(w.lang == "js" && member && w.text(i) == "#") {
		return i
	}
	switch w.lang {
	case "js":
		return w.defJS(start, i, end, owner, member)
	case "rust":
		return w.defRust(start, i, end, owner)
	case "kotlin":
		return w.defKotlin(start, i, end, owner, member)
	default:
		return w.defCurly(start, i, end, owner, member)
	}
}

// container records a type with members, then its members.
func (w *walker) container(kind, name, owner string, start, open, end int) int {
	stop := min(w.skip(open), end)
	w.nest(kind, name, owner, start, open, stop, func(full string) {
		w.block(open+1, min(w.match[open], end), full, true)
	})
	return stop
}

// nest adds a type around the members that read finds. The type's own hash
// leaves its members out, so editing one method does not touch the type.
func (w *walker) nest(kind, name, owner string, start, sigEnd, stop int, read func(full string)) {
	at := len(w.f.Symbols)
	full := name
	if owner != "" {
		full = owner + "." + name
	}
	if w.depth < maxDepth {
		w.depth++
		read(full)
		w.depth--
	}
	members := append([]Symbol(nil), w.f.Symbols[at:]...)
	spans := append([][2]int(nil), w.spans[at:]...)
	w.f.Symbols, w.spans = w.f.Symbols[:at], w.spans[:at]
	var inner [][2]int
	for _, s := range spans {
		if len(inner) == 0 || s[0] >= inner[len(inner)-1][1] { // not inside the one before
			inner = append(inner, s)
		}
	}
	w.add(kind, name, owner, start, sigEnd, stop, len(members) == 0, inner)
	w.f.Symbols = append(w.f.Symbols, members...)
	w.spans = append(w.spans, spans...)
}

func (w *walker) findOpen(i, end int) int {
	end = min(end, i+maxHeader)
	for j := i; j < end; j = w.skip(j) {
		switch w.text(j) {
		case "{":
			return j
		case ";", "}":
			return -1
		}
	}
	return -1
}

func (w *walker) defJS(start, i, end int, owner string, member bool) int {
	t := w.text(i)
	if !member {
		switch t {
		case "class", "interface", "enum", "namespace", "module":
			if !w.ident(i + 1) {
				return i
			}
			open := w.findOpen(i+2, end)
			if open < 0 {
				return i
			}
			kind := "type"
			if t == "class" {
				kind = "class"
			}
			if t == "enum" || t == "interface" {
				stop := w.skip(open)
				w.add(kind, w.text(i+1), owner, start, open, stop, true, nil)
				return stop
			}
			return w.container(kind, w.text(i+1), owner, start, open, end)
		case "type":
			if w.ident(i+1) && (w.text(i+2) == "=" || w.text(i+2) == "<") {
				stop := w.statementEnd(i+2, end)
				w.add("type", w.text(i+1), owner, start, i+2, stop, true, nil)
				return stop
			}
		case "function":
			j := i + 1
			if w.text(j) == "*" {
				j++
			}
			if !w.ident(j) {
				return i
			}
			name := w.text(j)
			p := w.skipAngles(j + 1)
			if w.text(p) != "(" {
				return i
			}
			open := w.bodyAfterParams(w.skip(p), end)
			if open < 0 {
				stop := w.statementEnd(w.skip(p), end) // overload or declaration
				w.add("func", name, owner, start, stop, stop, false, nil)
				return stop
			}
			w.add("func", name, owner, start, open, w.skip(open), false, nil)
			return w.skip(open)
		case "const", "let", "var":
			if !w.ident(i + 1) {
				return i
			}
			name := w.text(i + 1)
			eq := i + 2
			for eq < end && w.text(eq) != "=" && w.text(eq) != ";" && !(w.toks[eq].first && eq > i+2) {
				eq = w.skip(eq)
			}
			stop := w.statementEnd(i+1, end)
			kind, sigEnd := "var", min(eq, stop)
			if body := w.functionValue(eq+1, stop); body > 0 {
				kind, sigEnd = "func", body
			}
			w.add(kind, name, owner, start, sigEnd, stop, false, nil)
			return stop
		}
		return i
	}
	if modifiers[t] && w.text(i+1) != "(" && w.text(i+1) != "=" && w.text(i+1) != ":" {
		return i
	}
	if t == "#" {
		i++
	}
	name := w.text(i)
	p := w.skipAngles(i + 1)
	if w.text(p) == "?" || w.text(p) == "!" {
		p++
	}
	if w.text(p) == "(" {
		open := w.bodyAfterParams(w.skip(p), end)
		if open < 0 {
			stop := w.statementEnd(w.skip(p), end)
			w.add("method", name, owner, start, stop, stop, false, nil)
			return stop
		}
		w.add("method", name, owner, start, open, w.skip(open), false, nil)
		return w.skip(open)
	}
	stop := w.statementEnd(i, end)
	for eq := p; eq < stop; eq = w.skip(eq) {
		if w.text(eq) == "=" {
			if body := w.functionValue(eq+1, stop); body > 0 {
				w.add("method", name, owner, start, body, stop, false, nil)
			}
			break
		}
	}
	return max(stop, i+1)
}

// bodyAfterParams finds the "{" of a function body, stepping over a return
// type that may itself contain braces.
func (w *walker) bodyAfterParams(i, end int) int {
	if w.text(i) == "{" {
		return i
	}
	if w.text(i) != ":" {
		return -1
	}
	for j := i + 1; j < end; {
		t := w.text(j)
		if t == ";" || t == "}" || (w.toks[j].first && !continues(t) && t != "{" && !expectsMore(w.toks[j-1])) {
			return -1
		}
		if t == "{" {
			p := w.toks[j-1].text
			if p != ":" && p != "|" && p != "&" && p != "=>" && p != "<" && p != "," {
				return j
			}
		}
		j = w.skip(j)
	}
	return -1
}

// functionValue reports where the body of an arrow or function expression
// starts, or 0 when the value is not a function. One level of wrapping, as in
// memo(() => ...) or useCallback(...), counts as a function.
func (w *walker) functionValue(i, end int) int {
	for depth := 0; depth < 3 && i < end; depth++ {
		if w.text(i) == "async" {
			i++
		}
		if w.text(i) == "function" {
			for j := i + 1; j < end; j = w.skip(j) {
				if w.text(j) == "{" {
					return j
				}
			}
			return 0
		}
		i = w.skipAngles(i)
		j := i
		if w.text(i) == "(" || w.ident(i) {
			j = w.skip(i)
		}
		for k := j; k < end && k < j+40; k = w.skip(k) { // return type
			if t := w.text(k); t == "=>" {
				return k + 1
			} else if k == j && t != ":" {
				break
			}
		}
		for w.text(j) == "." && w.ident(j+1) {
			j += 2
		}
		j = w.skipAngles(j)
		if !w.ident(i) || w.text(j) != "(" {
			return 0
		}
		i, end = j+1, min(end, w.match[j])
	}
	return 0
}

func (w *walker) defRust(start, i, end int, owner string) int {
	switch t := w.text(i); t {
	case "fn":
		if !w.ident(i + 1) {
			return i
		}
		kind := "func"
		if owner != "" {
			kind = "method"
		}
		open := w.findOpen(i+2, end)
		if open < 0 {
			stop := w.statementEnd(i+2, end)
			w.add(kind, w.text(i+1), owner, start, stop, stop, false, nil)
			return stop
		}
		w.add(kind, w.text(i+1), owner, start, open, w.skip(open), false, nil)
		return w.skip(open)
	case "struct", "enum", "union":
		if !w.ident(i + 1) {
			return i
		}
		j := i + 2
		for j < end && w.text(j) != "{" && w.text(j) != ";" {
			j = w.skip(j)
		}
		stop := min(w.skip(j), end)
		w.add("type", w.text(i+1), owner, start, j, stop, true, nil)
		return stop
	case "trait", "mod":
		if !w.ident(i + 1) {
			return i
		}
		open := w.findOpen(i+2, end)
		if open < 0 {
			return i
		}
		if t == "mod" {
			w.block(open+1, min(w.match[open], end), owner, false)
			return w.skip(open)
		}
		return w.container("type", w.text(i+1), owner, start, open, end)
	case "impl":
		open := w.findOpen(i+1, end)
		if open < 0 {
			return i
		}
		name := ""
		for j := w.skipAngles(i + 1); j < open; {
			if w.text(j) == "where" {
				break
			}
			if w.text(j) == "for" {
				name = ""
			} else if w.ident(j) && name == "" || w.text(j-1) == "::" {
				name = w.text(j)
			}
			if k := w.skipAngles(j); k > j {
				j = k
			} else {
				j = w.skip(j)
			}
		}
		w.block(open+1, min(w.match[open], end), name, true)
		return w.skip(open)
	case "const", "static", "type":
		j := i + 1
		if w.text(j) == "mut" {
			j++
		}
		if w.ident(j) && w.text(j) != "fn" && w.text(j) != "unsafe" && owner == "" {
			stop := w.statementEnd(j, end)
			w.add("var", w.text(j), owner, start, stop, stop, false, nil)
			return stop
		}
	}
	return i
}

func (w *walker) defKotlin(start, i, end int, owner string, member bool) int {
	switch t := w.text(i); t {
	case "fun":
		j := w.skipAngles(i + 1)
		name, recv := "", owner
		for w.ident(j) {
			if name != "" {
				recv = name // extension function
			}
			name = w.text(j)
			j = w.skipAngles(j + 1)
			if w.text(j) == "?" {
				j++
			}
			if w.text(j) != "." {
				break
			}
			j++
		}
		if name == "" || w.text(j) != "(" {
			return i
		}
		kind := "func"
		if recv != "" {
			kind = "method"
		}
		j = w.skip(j)
		for j < end && w.text(j) != "{" && w.text(j) != "=" && !(w.toks[j].first && !continues(w.text(j))) {
			j = w.skip(j)
		}
		stop := j
		if w.text(j) == "{" {
			stop = w.skip(j)
		} else if w.text(j) == "=" {
			stop = w.statementEnd(j, end)
		}
		w.add(kind, name, recv, start, j, stop, false, nil)
		return stop
	case "class", "interface", "object":
		name, j := "Companion", i+1
		if w.ident(j) && !w.toks[j].first {
			name = w.text(j)
			j++
		} else if t != "object" || w.text(i-1) != "companion" {
			return i
		}
		for j < end && w.text(j) != "{" && !(w.toks[j].first && !continues(w.text(j)) && !expectsMore(w.toks[j-1])) {
			j = w.skip(j)
		}
		if j < end && w.text(j) == "{" {
			if name == "Companion" {
				w.block(j+1, min(w.match[j], end), owner, true)
				return w.skip(j)
			}
			return w.container("class", name, owner, start, j, end)
		}
		w.add("class", name, owner, start, j, j, true, nil)
		return j
	case "val", "var":
		if !member && w.ident(i+1) {
			stop := w.statementEnd(i+1, end)
			w.add("var", w.text(i+1), owner, start, stop, stop, false, nil)
			return stop
		}
		return w.statementEnd(i+1, end)
	}
	return i
}

// defCurly handles Java and C#.
func (w *walker) defCurly(start, i, end int, owner string, member bool) int {
	t := w.text(i)
	switch t {
	case "namespace":
		for j := i + 1; j < end; j++ {
			if w.text(j) == ";" {
				return j + 1
			}
			if w.text(j) == "{" {
				w.block(j+1, min(w.match[j], end), "", false)
				return w.skip(j)
			}
		}
	case "package", "import", "using":
		for j := i; j < end; j++ {
			if w.text(j) == ";" {
				return j + 1
			}
		}
	case "class", "interface", "enum", "record", "struct":
		n := i + 1
		if t == "record" && (w.text(n) == "struct" || w.text(n) == "class") {
			n++
		}
		if !w.ident(n) {
			return i
		}
		for j := n + 1; j < min(end, n+maxHeader); j = w.skip(j) {
			if w.text(j) == ";" {
				w.add("type", w.text(n), owner, start, j, j+1, true, nil)
				return j + 1
			}
			if w.text(j) == "{" {
				if t == "enum" && w.lang == "csharp" {
					w.add("type", w.text(n), owner, start, j, w.skip(j), true, nil)
					return w.skip(j)
				}
				return w.container("class", w.text(n), owner, start, j, end)
			}
		}
		return i
	}
	if !member {
		return i
	}
	if modifiers[t] {
		return i
	}
	// A member: find "name (" before any "=", ";" or "{".
	for j := i; j < end; {
		switch w.text(j) {
		case ";":
			return j + 1
		case "=", "=>":
			for ; j < end; j = w.skip(j) {
				if w.text(j) == ";" {
					return j + 1
				}
			}
			return end
		case "{":
			return w.skip(j)
		case "(":
			name := ""
			for k := j - 1; k >= i; k-- { // step back over <T>
				if w.ident(k) && w.skipAngles(k+1) == j {
					name = w.text(k)
					break
				}
			}
			if name == "" {
				return w.skip(j)
			}
			p := w.skip(j)
			for p < end && w.text(p) != "{" && w.text(p) != ";" && w.text(p) != "=>" {
				p = w.skip(p)
			}
			stop := min(w.skip(p), end)
			if w.text(p) == "=>" {
				for stop = p; stop < end && w.text(stop) != ";"; {
					stop = w.skip(stop)
				}
				stop = min(stop+1, end)
			}
			w.add("method", name, owner, start, p, stop, false, nil)
			return stop
		}
		if k := w.skipAngles(j); k > j {
			j = k
		} else {
			j = w.skip(j)
		}
	}
	return i
}

func (w *walker) python(i, end int, owner string) {
	for i < end {
		t := w.toks[i]
		if !t.first {
			i = w.skip(i)
			continue
		}
		start := i
		for w.text(i) == "@" && i < end { // decorators sit on their own lines
			for i++; i < end && !w.toks[i].first; {
				i = w.skip(i)
			}
		}
		d := i
		if w.text(d) == "async" {
			d++
		}
		kw := w.text(d)
		if (kw != "def" && kw != "class") || !w.ident(d+1) {
			if owner == "" && w.ident(i) && t.indent == 0 && (w.text(i+1) == "=" || w.text(i+1) == ":") && !w.kw[w.text(i)] {
				stop := w.lineEnd(i+1, end)
				w.add("var", w.text(i), "", i, min(i+2, stop), stop, false, nil)
				i = stop
				continue
			}
			i = max(w.lineEnd(i, end), i+1)
			continue
		}
		colon := d + 2
		for colon < end && w.text(colon) != ":" {
			colon = w.skip(colon)
		}
		stop := w.skip(colon)
		for stop < end && !(w.toks[stop].first && w.toks[stop].indent <= w.toks[start].indent) {
			stop = w.skip(stop)
		}
		stop = min(stop, end)
		name := w.text(d + 1)
		doc := ""
		if colon+1 < stop && w.toks[colon+1].kind == tString {
			doc = oneLine(strings.Trim(w.toks[colon+1].text, `"'`), 240)
		}
		at := len(w.f.Symbols)
		if kw == "class" {
			w.nest("class", name, owner, start, colon, stop, func(full string) { w.python(colon+1, stop, full) })
		} else {
			kind := "func"
			if owner != "" {
				kind = "method"
			}
			w.add(kind, name, owner, start, colon, stop, false, nil)
		}
		if doc != "" && at < len(w.f.Symbols) {
			w.f.Symbols[at].Doc = doc
		}
		i = stop
	}
}

func (w *walker) lineEnd(i, end int) int {
	for j := w.skip(i); j < end; j = w.skip(j) {
		if w.toks[j].first {
			return j
		}
	}
	return end
}

// claimImports marks import statements, because naming something in an import
// is not yet using it.
func (w *walker) claimImports() {
	for i := 0; i < len(w.toks); i++ {
		if !w.toks[i].first || w.claimed[i] {
			continue
		}
		next := w.text(i + 1)
		switch t := w.text(i); {
		case t == "import" && next != "(" && next != ".", t == "use" && w.lang == "rust", t == "using" && w.lang == "csharp",
			t == "from" && w.lang == "python", t == "package", t == "export" && (next == "{" || next == "*"):
		default:
			continue
		}
		stop := w.lineEnd(i, len(w.toks))
		if w.lang == "js" {
			stop = w.statementEnd(i, len(w.toks))
		}
		for ; i < stop; i++ {
			w.claimed[i] = true
		}
		i--
	}
}

func unquote(s string) string { return strings.Trim(s, "\"'`") }

func (w *walker) imports() {
	add := func(im Import) {
		if path.Base(w.f.Path) == "__init__.py" {
			im.Export = true // a package offers what its __init__ imports
		}
		w.f.Imports = append(w.f.Imports, im)
	}
	dotted := func(i int, sep string) (string, int) {
		var b strings.Builder
		for i < len(w.toks) && (w.ident(i) || w.text(i) == sep || w.text(i) == "*") {
			if b.Len() > 0 && w.toks[i].first {
				break
			}
			b.WriteString(w.text(i))
			i++
		}
		return b.String(), i
	}
	for i := 0; i < len(w.toks); i++ {
		t := w.text(i)
		switch w.lang {
		case "js":
			isFrom := t == "from" && i+1 < len(w.toks) && w.toks[i+1].kind == tString
			isBare := t == "import" && i+1 < len(w.toks) && w.toks[i+1].kind == tString
			isCall := (t == "require" || t == "import") && w.text(i+1) == "(" && i+2 < len(w.toks) && w.toks[i+2].kind == tString
			switch {
			case isFrom:
				im := Import{Path: unquote(w.toks[i+1].text)}
				for j := i - 1; j >= 0 && w.text(j) != "import" && i-j < 300; j-- {
					if w.text(j) == "export" {
						im.Export = true
						break
					}
					if !w.ident(j) || w.kw[w.text(j)] {
						continue
					}
					if w.text(j-1) == "as" && w.text(j-2) == "*" {
						im.Alias = w.text(j)
					} else {
						im.Names = append(im.Names, w.text(j))
					}
				}
				add(im)
			case isBare:
				add(Import{Path: unquote(w.toks[i+1].text)})
			case isCall:
				im := Import{Path: unquote(w.toks[i+2].text)}
				if w.text(i-1) == "=" && w.ident(i-2) {
					im.Alias = w.text(i - 2)
				} else if w.text(i-1) == "=" && w.text(i-2) == "}" {
					for j := i - 3; j >= 0 && w.text(j) != "{"; j-- {
						if w.ident(j) {
							im.Names = append(im.Names, w.text(j))
						}
					}
				}
				add(im)
			}
		case "python":
			if !w.toks[i].first {
				continue
			}
			if t == "import" {
				p, j := dotted(i+1, ".")
				im := Import{Path: p, Alias: p[strings.LastIndex(p, ".")+1:]}
				if w.text(j-1) != "as" && w.text(j) == "as" {
					im.Alias = w.text(j + 1)
				}
				add(im)
			} else if t == "from" {
				var p strings.Builder
				j := i + 1
				for ; j < len(w.toks) && w.text(j) != "import" && !w.toks[j].first; j++ {
					p.WriteString(w.text(j))
				}
				im := Import{Path: p.String()}
				stop := w.lineEnd(i, len(w.toks))
				for j++; j < stop; j++ {
					if w.ident(j) && w.text(j) != "as" {
						im.Names = append(im.Names, w.text(j))
					}
				}
				add(im)
			}
		case "java", "kotlin":
			if t == "package" && w.f.Package == "" && w.toks[i].first {
				w.f.Package, _ = dotted(i+1, ".")
			}
			if t == "import" && w.toks[i].first {
				j := i + 1
				if w.text(j) == "static" {
					j++
				}
				p, _ := dotted(j, ".")
				add(Import{Path: p, Alias: p[strings.LastIndex(p, ".")+1:]})
			}
		case "csharp":
			if t == "namespace" && w.f.Package == "" {
				w.f.Package, _ = dotted(i+1, ".")
			}
			if t == "using" && w.toks[i].first {
				p, j := dotted(i+1, ".")
				if w.text(j) == ";" {
					add(Import{Path: p})
				}
			}
		case "rust":
			if t == "mod" && w.ident(i+1) && w.text(i+2) == ";" {
				add(Import{Path: "self::" + w.text(i+1), Alias: w.text(i + 1)})
			}
			if t == "use" {
				p, j := dotted(i+1, "::")
				p = strings.TrimSuffix(p, "::")
				im := Import{Path: p, Alias: path.Base(strings.ReplaceAll(p, "::", "/"))}
				if w.text(j) == "{" {
					for k := j + 1; k < w.match[j] && k < len(w.toks); k++ {
						if w.ident(k) {
							im.Names = append(im.Names, w.text(k))
						}
					}
				} else {
					im.Names = []string{im.Alias}
				}
				add(im)
			}
		}
	}
}
