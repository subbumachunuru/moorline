// Package lang turns source files into symbols: what each file defines, what
// each definition uses, and fingerprints that ignore comments and formatting.
package lang

import (
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Ref is a name used by a piece of code, with the qualifier before the dot.
type Ref struct {
	Qual, Name string
}

// Symbol is one definition in a file.
type Symbol struct {
	Name  string
	Owner string // enclosing type, or a method's receiver
	Kind  string // func, method, class, type, var
	Line  int
	End   int
	Sig   string // one-line signature
	Doc   string
	// SigHash changes when callers may need to change; BodyHash changes
	// when behaviour may have changed. Neither sees comments or whitespace.
	SigHash  string
	BodyHash string
	Refs     []Ref
	// Members are a type's fields, or the values it allows. Quoted ones come
	// from a union of strings, such as 'open' | 'paid'.
	Members []string
	// Group ties together constants that stand for the values of one type.
	Group string
	Shape []uint32 // minhash of the code's structure, for near-copies
}

// Qual is the symbol's name within its file, such as "Cart.Total".
func (s *Symbol) Qual() string {
	if s.Owner != "" {
		return s.Owner + "." + s.Name
	}
	return s.Name
}

// Import is a module a file uses, with the names it brings in.
type Import struct {
	Path   string
	Alias  string
	Names  []string
	Export bool // also re-exported, as in "export * from"
}

// File is everything moorline knows about one file's contents.
type File struct {
	Path    string
	Lang    string
	Lines   int
	Package string
	Imports []Import
	Symbols []Symbol
	Refs    []Ref // used outside any symbol
	Names   map[string]int
	Text    map[string]int
	Test    bool
	Hash    string // whole contents; for code, comments and layout do not count
}

// Outline is a hash of every signature in the file. It stays the same while
// only function bodies change.
func (f *File) Outline() string {
	if len(f.Symbols) == 0 {
		return f.Hash
	}
	h := sha256.New()
	for i := range f.Symbols {
		h.Write([]byte(f.Symbols[i].Qual() + " " + f.Symbols[i].SigHash + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}

var byExt = map[string]string{
	".go": "go", ".py": "python", ".pyi": "python",
	".js": "js", ".jsx": "js", ".mjs": "js", ".cjs": "js",
	".ts": "ts", ".tsx": "ts", ".mts": "ts", ".cts": "ts",
	".java": "java", ".kt": "kotlin", ".kts": "kotlin", ".cs": "csharp", ".rs": "rust",
}

var textExt = map[string]bool{
	".md": true, ".mdx": true, ".txt": true, ".rst": true, ".yaml": true, ".yml": true, ".toml": true,
	".json": true, ".sql": true, ".graphql": true, ".gql": true, ".proto": true, ".html": true, ".css": true,
	".scss": true, ".vue": true, ".svelte": true, ".sh": true, ".rb": true, ".php": true, ".swift": true,
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".hpp": true, ".dart": true, ".ex": true, ".exs": true,
	".scala": true, ".tf": true, ".xml": true, ".gradle": true, ".properties": true, ".ini": true, ".cfg": true,
	".tmpl": true, ".bat": true, ".ps1": true, ".lua": true, ".m": true, ".mm": true,
}

// Detect names a file's language: a parsed one, "text" for files that are
// only searched by words, or "" for files moorline skips.
func Detect(p string) string {
	base := strings.ToLower(path.Base(p))
	for _, s := range []string{".min.js", ".min.css", ".map", ".lock", ".pb.go", ".snap"} {
		if strings.HasSuffix(base, s) {
			return ""
		}
	}
	switch base {
	case "package-lock.json", "pnpm-lock.yaml", "npm-shrinkwrap.json", "go.sum":
		return ""
	case "dockerfile", "makefile", "go.mod":
		return "text"
	}
	for _, d := range strings.Split(path.Dir(p), "/") {
		switch d {
		case "node_modules", "vendor", "third_party", "dist", ".git", "__pycache__", ".moor":
			return ""
		}
	}
	ext := strings.ToLower(path.Ext(base))
	if l := byExt[ext]; l != "" {
		return l
	}
	if textExt[ext] {
		return "text"
	}
	return ""
}

// Plain reports whether a path has only characters that can be seen. Others,
// such as a line break, are used to forge output, and are never needed.
func Plain(p string) bool {
	for _, r := range p {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return utf8.ValidString(p)
}

// ShowPath is a path as it can be printed: on one line, with nothing unseen.
func ShowPath(p string) string {
	if Plain(p) {
		return p
	}
	return strconv.Quote(p)
}

// Visible replaces control characters in a line, all but tabs. They could
// start a new line or move the cursor where the text is shown.
func Visible(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || unicode.IsPrint(r) || r == utf8.RuneError:
			return r
		case r < 0x20:
			return 0x2400 + r // its picture, such as ␍
		case unicode.Is(unicode.Zs, r):
			return ' '
		}
		return '\uFFFD'
	}, s)
}

// Clean makes one line of foreign text safe to print.
func Clean(s string) string { return Visible(HideSecrets(s)) }

// IsTest reports whether a path looks like a test.
func IsTest(p string) bool {
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	low := strings.ToLower(stem)
	if strings.HasSuffix(low, "_test") || strings.HasPrefix(low, "test_") || low == "conftest" ||
		strings.HasSuffix(low, ".test") || strings.HasSuffix(low, ".spec") ||
		strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "IT") {
		return true
	}
	for _, d := range strings.Split(path.Dir(p), "/") {
		switch d {
		case "test", "tests", "__tests__", "testdata", "e2e", "spec":
			return true
		}
	}
	return false
}

// source is a parsed file with the tokens it was read from.
type source struct {
	file     *File
	text     string
	toks     []token
	comments []comment
	spans    [][2]int // token range of each symbol, in step with file.Symbols
	loose    []token  // tokens outside every symbol, imports left out
}

// Parse reads a file. It never fails: code it cannot follow yields fewer
// symbols, and the words are still indexed.
func Parse(p string, src []byte) *File {
	s := read(p, src)
	f := s.file
	if f.Lang == "text" || f.Lang == "" {
		addWords(f.Text, s.text, 1)
		f.Hash = hashTokens([]token{{text: s.text}})
		return f
	}
	f.Hash = hashTokens(s.toks)
	for _, c := range s.comments {
		addWords(f.Text, c.text, 1)
	}
	for _, t := range s.toks {
		if t.kind == tIdent || (t.kind == tString && len(t.text) < 400) {
			addWords(f.Text, t.text, 1)
		}
	}
	for i := range f.Symbols {
		addWords(f.Names, f.Symbols[i].Name, 1)
	}
	return f
}

func read(p string, src []byte) *source {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	s := &source{text: text, file: &File{
		Path: p, Lang: Detect(p), Test: IsTest(p),
		Lines: strings.Count(string(src), "\n") + 1,
		Names: map[string]int{}, Text: map[string]int{},
	}}
	switch s.file.Lang {
	case "", "text":
	case "go":
		parseGo(s)
	default:
		parseGeneric(s)
	}
	return s
}

func addWords(m map[string]int, s string, n int) {
	for _, w := range Words(s) {
		m[w] += n
	}
}

func hashTokens(toks []token) string {
	h := sha256.New()
	for _, t := range toks {
		h.Write([]byte(t.text))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}

const shapeSize = 24

// shape is a minhash over runs of five tokens, with the symbol's own name
// masked, so a copied and renamed function keeps the same shape.
func shape(toks []token, name string) []uint32 {
	const run = 5
	if len(toks) < 40 {
		return nil // too small to call anything a copy
	}
	mins := make([]uint32, shapeSize)
	for i := range mins {
		mins[i] = ^uint32(0)
	}
	for i := 0; i+run <= len(toks); i++ {
		h := fnv.New32a()
		for _, t := range toks[i : i+run] {
			if t.text == name {
				h.Write([]byte{1})
			} else {
				h.Write([]byte(t.text))
			}
			h.Write([]byte{0})
		}
		v := h.Sum32()
		for k := range mins {
			x := (v ^ uint32(k)*0x9E3779B1) * 0x85EBCA6B
			x ^= x >> 13
			x *= 0xC2B2AE35
			x ^= x >> 16
			if x < mins[k] {
				mins[k] = x
			}
		}
	}
	return mins
}

// Similarity estimates how much two symbols' code overlaps, from 0 to 1.
func Similarity(a, b *Symbol) float64 {
	if len(a.Shape) == 0 || len(a.Shape) != len(b.Shape) {
		return 0
	}
	same := 0
	for i := range a.Shape {
		if a.Shape[i] == b.Shape[i] {
			same++
		}
	}
	return float64(same) / float64(len(a.Shape))
}

// collectRefs lists the names used in a token range, once each.
func collectRefs(toks []token, skip string, keywords map[string]bool) []Ref {
	seen := map[Ref]bool{}
	var out []Ref
	for i, t := range toks {
		if t.kind != tIdent || len(t.text) < 2 || keywords[t.text] || t.text == skip {
			continue
		}
		r := Ref{Name: t.text}
		if i >= 2 && (toks[i-1].text == "." || toks[i-1].text == "::") {
			r.Qual = "?"
			if toks[i-2].kind == tIdent {
				r.Qual = toks[i-2].text
			}
		}
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// typeMap maps variable names to type names. A name with two different types
// maps to "", because a wrong link is worse than a missing one.
type typeMap map[string]string

func (m typeMap) add(name, typ string) {
	if old, ok := m[name]; ok && old != typ {
		typ = ""
	}
	m[name] = typ
}

// typeRefs replaces variable qualifiers with their types where known.
func typeRefs(refs []Ref, types map[string]string) []Ref {
	for i := range refs {
		if t := types[refs[i].Qual]; t != "" {
			refs[i].Qual = t
		}
	}
	return refs
}

func oneLine(s string, max int) string {
	if strings.ContainsAny(s, "\"'`") || strings.Contains(s, "KEY-----") {
		s = HideSecrets(s) // before a cut could make a secret hard to see
	}
	return Short(strings.Join(strings.Fields(s), " "), max)
}

// Short cuts a text to at most max characters.
func Short(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// docBefore returns the comment block that ends right above a line.
func docBefore(comments []comment, line int) string {
	var parts []string
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.endLine >= line {
			continue
		}
		if c.endLine != line-1 {
			break
		}
		parts = append([]string{cleanComment(c.text)}, parts...)
		line = c.line
	}
	return oneLine(strings.Join(parts, " "), 240)
}

func cleanComment(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSpace(l)
		l = strings.TrimLeft(l, "/*#! ")
		lines[i] = strings.TrimSuffix(strings.TrimSpace(l), "*/")
	}
	return strings.Join(lines, " ")
}
