package lang

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokKind uint8

const (
	tIdent tokKind = iota
	tNumber
	tString
	tPunct
)

// token is one lexical element. Comments are not tokens: they are collected
// separately, so that hashes of code ignore comments and formatting.
type token struct {
	kind     tokKind
	text     string
	line     int // 1-based line the token starts on
	endLine  int
	off, end int
	first    bool // first token on its line
	indent   int  // column of the line's first token, set when first
}

type comment struct {
	line, endLine int
	text          string
}

// syntax describes how to split a language into tokens.
type syntax struct {
	line         []string // line comment openers
	block        bool     // /* */ comments
	nestedBlock  bool
	quotes       string // characters that open a string
	triple       bool   // """ strings
	template     bool   // JS template literals
	regex        bool   // JS regex literals
	lifetimes    bool   // Rust 'a
	verbatim     bool   // C# @"..."
	dollarIdents bool
}

type lexer struct {
	src      string
	syn      syntax
	pos      int
	line     int
	lineOff  int
	fresh    bool
	toks     []token
	comments []comment
}

func lex(src string, syn syntax) ([]token, []comment) {
	l := &lexer{src: src, syn: syn, line: 1, fresh: true}
	l.run(false)
	return l.toks, l.comments
}

func (l *lexer) emit(kind tokKind, start, startLine, startLineOff int) {
	t := token{kind: kind, text: l.src[start:l.pos], line: startLine, endLine: l.line, off: start, end: l.pos}
	if l.fresh {
		t.first, t.indent = true, indentWidth(l.src[startLineOff:start])
		l.fresh = false
	}
	l.toks = append(l.toks, t)
}

func indentWidth(s string) int {
	n := 0
	for _, r := range s {
		if r == '\t' {
			n += 8 - n%8
		} else {
			n++
		}
	}
	return n
}

// advance moves n bytes forward, keeping the line counter right.
func (l *lexer) advance(n int) {
	for i := 0; i < n && l.pos < len(l.src); i++ {
		if l.src[l.pos] == '\n' {
			l.line++
			l.lineOff = l.pos + 1
			l.fresh = true
		}
		l.pos++
	}
}

func (l *lexer) has(s string) bool { return strings.HasPrefix(l.src[l.pos:], s) }

// run lexes until the end, or, inside a template literal, until the brace
// that closes the current ${ } expression.
func (l *lexer) run(inTemplate bool) {
	depth := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f':
			l.advance(1)
			continue
		case l.comment():
			continue
		}
		start, sl, so := l.pos, l.line, l.lineOff
		r, size := utf8.DecodeRuneInString(l.src[l.pos:])
		switch {
		case l.syn.triple && (l.has(`"""`) || (strings.Contains(l.syn.quotes, "'") && l.has("'''"))):
			l.scanTriple(l.src[l.pos : l.pos+3])
			l.emitString(start, sl, so)
		case l.syn.lifetimes && c == '\'':
			if l.scanRustQuote() {
				l.emitString(start, sl, so)
			} else {
				l.emit(tPunct, start, sl, so)
			}
		case l.syn.verbatim && l.has(`@"`):
			l.advance(2)
			for l.pos < len(l.src) {
				if l.has(`""`) {
					l.advance(2)
				} else if l.src[l.pos] == '"' {
					l.advance(1)
					break
				} else {
					l.advance(1)
				}
			}
			l.emitString(start, sl, so)
		case l.syn.template && c == '`':
			l.scanTemplate()
		case strings.IndexByte(l.syn.quotes, c) >= 0:
			l.scanQuoted(c)
			l.emitString(start, sl, so)
		case l.syn.regex && c == '/' && l.regexAllowed() && l.scanRegex():
			l.emitString(start, sl, so)
		case isIdentStart(r) || (c == '$' && l.syn.dollarIdents):
			l.pos += size
			for l.pos < len(l.src) {
				r, size = utf8.DecodeRuneInString(l.src[l.pos:])
				if !isIdentStart(r) && !unicode.IsDigit(r) && !(r == '$' && l.syn.dollarIdents) {
					break
				}
				l.pos += size
			}
			l.emit(tIdent, start, sl, so)
		case c >= '0' && c <= '9':
			for l.pos < len(l.src) && isNumberByte(l.src[l.pos]) {
				l.pos++
			}
			l.emit(tNumber, start, sl, so)
		default:
			if inTemplate {
				if c == '{' {
					depth++
				} else if c == '}' {
					if depth == 0 {
						return
					}
					depth--
				}
			}
			n := size
			if l.has("=>") || l.has("->") || l.has("::") {
				n = 2
			}
			l.advance(n)
			l.emit(tPunct, start, sl, so)
		}
	}
}

func isIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }

func isNumberByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_'
}

// emitString emits a token whose "fresh" state belongs to where it started,
// because a multi-line string moves the lexer to a new line.
func (l *lexer) emitString(start, sl, so int) {
	first := len(l.toks) == 0 || l.toks[len(l.toks)-1].endLine < sl
	l.fresh = first
	l.emit(tString, start, sl, so)
	l.fresh = false
}

func (l *lexer) comment() bool {
	for _, p := range l.syn.line {
		if l.has(p) {
			start := l.pos
			end := strings.IndexByte(l.src[l.pos:], '\n')
			if end < 0 {
				end = len(l.src) - l.pos
			}
			l.pos += end
			l.comments = append(l.comments, comment{l.line, l.line, l.src[start:l.pos]})
			return true
		}
	}
	if !l.syn.block || !l.has("/*") {
		return false
	}
	start, sl, fresh := l.pos, l.line, l.fresh
	l.advance(2)
	depth := 1
	for l.pos < len(l.src) && depth > 0 {
		switch {
		case l.has("*/"):
			depth--
			l.advance(2)
		case l.syn.nestedBlock && l.has("/*"):
			depth++
			l.advance(2)
		default:
			l.advance(1)
		}
	}
	if l.line == sl {
		l.fresh = fresh
	}
	l.comments = append(l.comments, comment{sl, l.line, l.src[start:l.pos]})
	return true
}

func (l *lexer) scanTriple(q string) {
	l.advance(3)
	for l.pos < len(l.src) {
		if l.src[l.pos] == '\\' {
			l.advance(2)
		} else if l.has(q) {
			l.advance(3)
			return
		} else {
			l.advance(1)
		}
	}
}

func (l *lexer) scanQuoted(q byte) {
	l.advance(1)
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case '\\':
			l.advance(2)
		case q:
			l.advance(1)
			return
		case '\n':
			if !l.syn.lifetimes { // Rust strings may span lines; others end here
				return
			}
			l.advance(1)
		default:
			l.advance(1)
		}
	}
}

// scanRustQuote consumes a char literal and reports true, or only the quote
// of a lifetime and reports false.
func (l *lexer) scanRustQuote() bool {
	rest := l.src[l.pos+1:]
	if strings.HasPrefix(rest, "\\") {
		l.scanQuoted('\'')
		return true
	}
	_, n := utf8.DecodeRuneInString(rest)
	if len(rest) > n && rest[n] == '\'' {
		l.advance(n + 2)
		return true
	}
	l.advance(1)
	return false
}

// scanTemplate emits the literal parts as strings and lexes ${ } as code.
func (l *lexer) scanTemplate() {
	start, sl, so := l.pos, l.line, l.lineOff
	l.advance(1)
	for l.pos < len(l.src) {
		switch {
		case l.src[l.pos] == '\\':
			l.advance(2)
		case l.src[l.pos] == '`':
			l.advance(1)
			l.emitString(start, sl, so)
			return
		case l.has("${"):
			l.emitString(start, sl, so)
			l.advance(2)
			l.run(true)
			start, sl, so = l.pos, l.line, l.lineOff
			if l.pos < len(l.src) {
				l.advance(1)
			}
		default:
			l.advance(1)
		}
	}
	l.emitString(start, sl, so)
}

// regexAllowed guesses from the previous token whether "/" starts a regex
// rather than a division.
func (l *lexer) regexAllowed() bool {
	if len(l.toks) == 0 {
		return true
	}
	p := l.toks[len(l.toks)-1]
	switch p.kind {
	case tNumber, tString:
		return false
	case tIdent:
		switch p.text {
		case "return", "typeof", "case", "in", "of", "delete", "void", "throw", "new", "else", "do", "await", "yield":
			return true
		}
		return false
	}
	// "<" comes before "/" in a closing JSX tag.
	return p.text != ")" && p.text != "]" && p.text != "}" && p.text != "<"
}

func (l *lexer) scanRegex() bool {
	inClass := false
	for i := l.pos + 1; i < len(l.src); i++ {
		switch l.src[i] {
		case '\n':
			return false
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '/':
			if !inClass {
				l.pos = i + 1
				return true
			}
		}
	}
	return false
}
