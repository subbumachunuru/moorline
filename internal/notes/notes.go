// Package notes keeps what code cannot say: decisions, rules and traps. Each
// note is tied to the code it describes by a fingerprint, so moorline can
// tell when the code has moved on and the note may no longer be true.
package notes

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/index"
)

// Dir is where notes live, relative to the repository root.
const Dir = ".moor/notes"

// Types are the kinds of note. A lesson says what went wrong once, and what
// to look for. A dismissed note is a review finding that was checked and is
// wrong. An area sums up one part of the project.
var Types = []string{"decision", "rule", "gotcha", "concept", Lesson, Dismissed, Area}

const (
	Lesson    = "lesson"
	Dismissed = "dismissed"
	Area      = "area"
)

// MaxSummary keeps area summaries short, in characters: they are read often.
const MaxSummary = 1500

// Anchor ties a note to a file or to one symbol in it.
type Anchor struct {
	Target    string // "path", "path#Symbol", or "folder/" for an area
	Sig, Body string
}

// Note is one Markdown file in .moor/notes.
type Note struct {
	ID       string
	Type     string
	Title    string
	Anchors  []Anchor
	Scope    []string // path globs a rule covers
	Terms    []string // extra words people use for this
	On       []string // "bugfix" or "always"
	Forbid   []*regexp.Regexp
	Require  []string // files that must change when the scope changes
	Severity string   // error or warn
	Body     string
	Source   string   // where a lesson comes from, such as "commit 1a2b3c4d5"
	Finding  string   // for dismissed notes: the kind of moor check finding it answers
	Draft    bool     // waits for a person's yes, and is not used until then
	extra    []string // header lines moorline does not know
}

var idRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

// Slug makes a note id from a title.
func Slug(title string) string {
	s := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	return s
}

// Parse reads a note: "key: value" lines between two "---" lines, then the
// body. A key may repeat.
func Parse(id, text string) (*Note, error) {
	n := &Note{ID: id, Type: "decision", Severity: "warn"}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return nil, fmt.Errorf("note %s: must start with a --- line", id)
	}
	head, body, ok := strings.Cut(rest, "\n---")
	if !ok {
		return nil, fmt.Errorf("note %s: the header has no closing --- line", id)
	}
	n.Body = strings.TrimSpace(body)
	for _, l := range strings.Split(head, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			return nil, fmt.Errorf("note %s: expected \"key: value\", got %q", id, l)
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "type":
			n.Type = v
		case "title":
			n.Title = v
		case "anchor":
			n.Anchors = append(n.Anchors, parseAnchor(v))
		case "scope":
			n.Scope = append(n.Scope, v)
		case "terms":
			n.Terms = append(n.Terms, commaList(v)...)
		case "on":
			n.On = append(n.On, commaList(v)...)
		case "forbid":
			re, err := regexp.Compile(v)
			if err != nil {
				return nil, fmt.Errorf("note %s: forbid: %w", id, err)
			}
			n.Forbid = append(n.Forbid, re)
		case "require":
			n.Require = append(n.Require, v)
		case "severity":
			n.Severity = v
		case "source":
			n.Source = v
		case "finding":
			n.Finding = v
		case "status":
			if v != "draft" {
				return nil, fmt.Errorf("note %s: status can only be draft; leave it out for a note in use", id)
			}
			n.Draft = true
		default:
			n.extra = append(n.extra, l)
		}
	}
	return n, n.Validate()
}

// Validate reports the first thing wrong with a note.
func (n *Note) Validate() error {
	if !idRE.MatchString(n.ID) {
		return fmt.Errorf("note id %q: use lowercase letters, digits and dashes", n.ID)
	}
	if strings.TrimSpace(n.Title) == "" {
		return fmt.Errorf("note %s: needs a title", n.ID)
	}
	if !contains(Types, n.Type) {
		return fmt.Errorf("note %s: type must be one of %s", n.ID, strings.Join(Types, ", "))
	}
	if n.Severity != "error" && n.Severity != "warn" {
		return fmt.Errorf("note %s: severity must be error or warn", n.ID)
	}
	for _, o := range n.On {
		if o != "bugfix" && o != "always" {
			return fmt.Errorf("note %s: on must be bugfix or always", n.ID)
		}
	}
	if len(n.Require) > 0 && len(n.Scope) == 0 {
		return fmt.Errorf("note %s: require needs a scope, to say which changes it applies to", n.ID)
	}
	if n.Type == Dismissed && (len(n.Anchors) == 0 || strings.TrimSpace(n.Body) == "") {
		return fmt.Errorf("note %s: a dismissed finding needs an anchor, and a body that says why it is wrong", n.ID)
	}
	if n.Type == Area && (len(n.Anchors) != 1 || !strings.HasSuffix(n.Anchors[0].Target, "/")) {
		return fmt.Errorf("note %s: an area needs one anchor, a folder that ends in /", n.ID)
	}
	if n.Type == Area && len(n.Body) > MaxSummary {
		return fmt.Errorf("note %s: an area summary can have %d characters, and this one has %d", n.ID, MaxSummary, len(n.Body))
	}
	for _, v := range append(append([]string{n.Title, n.Type, n.Source, n.Finding}, n.Scope...), n.Require...) {
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("note %s: header values must be on one line", n.ID)
		}
	}
	for _, a := range n.Anchors {
		if strings.ContainsAny(a.Target, "\n\r") {
			return fmt.Errorf("note %s: header values must be on one line", n.ID)
		}
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func commaList(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func parseAnchor(v string) Anchor {
	a := Anchor{}
	for {
		i := strings.LastIndexByte(v, ' ')
		if i < 0 {
			break
		}
		if x, ok := strings.CutPrefix(v[i+1:], "sig="); ok {
			a.Sig = x
		} else if x, ok := strings.CutPrefix(v[i+1:], "body="); ok {
			a.Body = x
		} else {
			break
		}
		v = strings.TrimSpace(v[:i])
	}
	a.Target = v
	return a
}

// String is the note as it is written to disk.
func (n *Note) String() string {
	var b strings.Builder
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
	}
	b.WriteString("---\n")
	line("type", n.Type)
	line("title", n.Title)
	for _, a := range n.Anchors {
		v := a.Target
		if a.Sig != "" {
			v += " sig=" + a.Sig + " body=" + a.Body
		}
		line("anchor", v)
	}
	for _, s := range n.Scope {
		line("scope", s)
	}
	line("terms", strings.Join(n.Terms, ", "))
	line("on", strings.Join(n.On, ", "))
	for _, f := range n.Forbid {
		line("forbid", f.String())
	}
	for _, r := range n.Require {
		line("require", r)
	}
	if n.Severity != "warn" {
		line("severity", n.Severity)
	}
	line("source", n.Source)
	line("finding", n.Finding)
	if n.Draft {
		line("status", "draft")
	}
	for _, x := range n.extra {
		b.WriteString(x + "\n")
	}
	b.WriteString("---\n\n" + strings.TrimSpace(n.Body) + "\n")
	return b.String()
}

// Load reads every note. A broken note is reported, not fatal, so that one
// bad file cannot hide the others.
func Load(root string) ([]*Note, []error) {
	files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(Dir), "*.md"))
	texts := map[string]string{}
	var errs []error
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		texts[path.Base(filepath.ToSlash(f))] = string(b)
	}
	ns, more := LoadTexts(texts)
	return ns, append(errs, more...)
}

// LoadTexts parses notes from file names (such as "x.md") and their text,
// for notes read from a commit rather than from disk.
func LoadTexts(texts map[string]string) ([]*Note, []error) {
	names := make([]string, 0, len(texts))
	for name := range texts {
		names = append(names, name)
	}
	sort.Strings(names)
	var ns []*Note
	var errs []error
	for _, name := range names {
		id := strings.TrimSuffix(name, ".md")
		if id == "README" || id == name {
			continue
		}
		n, err := Parse(id, texts[name])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		ns = append(ns, n)
	}
	return ns, errs
}

func file(root, id string) (string, error) {
	if !idRE.MatchString(id) {
		return "", fmt.Errorf("%q is not a note id", id)
	}
	return filepath.Join(root, filepath.FromSlash(Dir), id+".md"), nil
}

// Save writes a note.
func (n *Note) Save(root string) error {
	if err := n.Validate(); err != nil {
		return err
	}
	p, err := file(root, n.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(n.String()), 0o644)
}

// Exists reports whether a note id is taken.
func Exists(root, id string) bool {
	p, err := file(root, id)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// Remove deletes a note.
func Remove(root, id string) error {
	p, err := file(root, id)
	if err != nil {
		return err
	}
	if err := os.Remove(p); os.IsNotExist(err) {
		return fmt.Errorf("there is no note %q", id)
	} else if err != nil {
		return err
	}
	return nil
}

// State says how an anchor compares with the code today.
type State int

const (
	Fresh      State = iota // the code is exactly as it was
	BodyMoved               // same signature, different behaviour
	Moved                   // unchanged, but somewhere else now
	SigChanged              // the contract itself changed
	Gone                    // the code no longer exists
	Unverified              // never fingerprinted
)

func (s State) String() string {
	return [...]string{"fresh", "code changed", "moved", "signature changed", "gone", "unverified"}[s]
}

// Check compares an anchor with the index. For Moved, at is the new target.
func (a Anchor) Check(ix *index.Index) (st State, at string) {
	if strings.HasSuffix(a.Target, "/") {
		switch now := ix.AreaPrint(strings.TrimSuffix(a.Target, "/")); {
		case now == "":
			return Gone, ""
		case a.Sig == "":
			return Unverified, ""
		case a.Sig != now:
			return SigChanged, ""
		}
		return Fresh, ""
	}
	p, sym, isSym := strings.Cut(a.Target, "#")
	fi, ok := ix.ByPath[p]
	if !isSym {
		switch {
		case !ok && a.Body != "":
			for _, f := range ix.Files {
				if f.Hash == a.Body {
					return Moved, f.Path
				}
			}
			return Gone, ""
		case !ok:
			return Gone, ""
		case a.Sig == "":
			return Unverified, ""
		}
		return compare(a, ix.Files[fi].Outline(), ix.Files[fi].Hash), ""
	}
	if ok {
		if sig, body, n := overloads(ix, fi, sym); n > 1 && a.Sig == sig {
			return compare(a, sig, body), "" // made for all of them together
		}
		found := false
		worst := Fresh
		for _, id := range ix.SymbolsOf(fi) {
			s := ix.Syms[id]
			if s.Qual() != sym {
				continue
			}
			if a.Sig == "" {
				return Unverified, ""
			}
			if st := compare(a, s.SigHash, s.BodyHash); st == Fresh {
				return Fresh, "" // one of several overloads matches
			} else if !found || st < worst {
				worst = st
			}
			found = true
		}
		if found {
			return worst, ""
		}
	}
	if a.Body != "" {
		name := sym[strings.LastIndexByte(sym, '.')+1:]
		for _, id := range ix.Named(name) {
			if ix.Syms[id].BodyHash == a.Body {
				return Moved, ix.ID(id)
			}
		}
	}
	return Gone, ""
}

// overloads fingerprints all definitions of a name in a file together.
func overloads(ix *index.Index, file int, sym string) (sig, body string, n int) {
	for _, id := range ix.SymbolsOf(file) {
		if s := ix.Syms[id]; s.Qual() == sym {
			sig, body = sig+s.SigHash, body+s.BodyHash
			n++
		}
	}
	if n > 1 {
		short := func(s string) string {
			h := sha256.Sum256([]byte(s))
			return hex.EncodeToString(h[:5])
		}
		sig, body = short(sig), short(body)
	}
	return sig, body, n
}

// Exact reports whether the code is just as it was, every overload of it.
// Check is content when one of them matches; a dismissal must not be.
func (a Anchor) Exact(ix *index.Index) bool {
	if p, sym, ok := strings.Cut(a.Target, "#"); ok {
		fi, ok := ix.ByPath[p]
		if !ok {
			return false
		}
		sig, body, n := overloads(ix, fi, sym)
		return n > 0 && a.Sig == sig && a.Body == body
	}
	st, _ := a.Check(ix)
	return st == Fresh
}

func compare(a Anchor, sig, body string) State {
	switch {
	case a.Sig != sig:
		return SigChanged
	case a.Body != body:
		return BodyMoved
	}
	return Fresh
}

// State is the worst state among a note's anchors.
func (n *Note) State(ix *index.Index) State {
	worst := Fresh
	for _, a := range n.Anchors {
		if st, _ := a.Check(ix); st > worst {
			worst = st
		}
	}
	return worst
}

// Verify records that the note is true for the code as it is now. It follows
// moved code, and fails if an anchor points at nothing.
func (n *Note) Verify(ix *index.Index) error {
	out := append([]Anchor(nil), n.Anchors...)
	for i := range out {
		a := &out[i]
		if st, at := a.Check(ix); st == Moved {
			a.Target = at
		}
		if strings.HasSuffix(a.Target, "/") {
			if a.Sig = ix.AreaPrint(strings.TrimSuffix(a.Target, "/")); a.Sig == "" {
				return fmt.Errorf("note %s: %s is not an area of this project: moor area lists them", n.ID, a.Target)
			}
			a.Body = a.Sig
			continue
		}
		p, sym, isSym := strings.Cut(a.Target, "#")
		fi, ok := ix.ByPath[p]
		if !ok {
			return fmt.Errorf("note %s: no indexed file %s", n.ID, p)
		}
		if !isSym {
			a.Sig, a.Body = ix.Files[fi].Outline(), ix.Files[fi].Hash
			continue
		}
		ok = false
		var near []string
		for _, id := range ix.SymbolsOf(fi) {
			s := ix.Syms[id]
			if s.Qual() == sym {
				a.Sig, a.Body, ok = s.SigHash, s.BodyHash, true
				break
			}
			if s.Name == sym || strings.HasSuffix(s.Qual(), "."+sym) {
				near = append(near, s.Qual())
			}
		}
		if !ok {
			hint := ""
			if len(near) > 0 {
				hint = " (did you mean " + strings.Join(near, " or ") + "?)"
			}
			return fmt.Errorf("note %s: %s defines no %s%s", n.ID, p, sym, hint)
		}
		if n.Type == Dismissed {
			a.Sig, a.Body, _ = overloads(ix, fi, sym)
		}
	}
	n.Anchors = out
	return nil
}

// Covers reports whether a rule's scope includes a path. A note without a
// scope covers the files it is anchored to.
func (n *Note) Covers(p string) bool {
	for _, g := range n.Scope {
		if Glob(g, p) {
			return true
		}
	}
	return len(n.Scope) == 0 && n.AnchoredIn(p)
}

// AnchoredIn reports whether any anchor is in this file.
func (n *Note) AnchoredIn(p string) bool {
	for _, a := range n.Anchors {
		if f, _, _ := strings.Cut(a.Target, "#"); f == p {
			return true
		}
	}
	return false
}

// Glob matches a path against a pattern where * stays inside one folder and
// ** crosses folders. A pattern that names a folder covers what is in it.
func Glob(pattern, p string) bool {
	pattern = strings.TrimSuffix(strings.TrimPrefix(pattern, "./"), "/")
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i++
		case pattern[i] == '*':
			b.WriteString("[^/]*")
		case pattern[i] == '?':
			b.WriteString("[^/]")
		case pattern[i] == '{':
			if j := strings.IndexByte(pattern[i:], '}'); j > 0 {
				alts := strings.Split(pattern[i+1:i+j], ",")
				for k := range alts {
					alts[k] = regexp.QuoteMeta(alts[k])
				}
				b.WriteString("(?:" + strings.Join(alts, "|") + ")")
				i += j
				continue
			}
			b.WriteString(`\{`)
		default:
			b.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	b.WriteString("(?:/.*)?$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(p)
}
