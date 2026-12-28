package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// Tokens estimates the size of text for a model.
func Tokens(s string) int { return (len(s) + 3) / 4 }

// NoteHit is a note that applies to a request.
type NoteHit struct {
	Note  *notes.Note
	Score float64
	State notes.State
}

var bugRE = regexp.MustCompile(`(?i)\b(bug|fix(es|ed|ing)?|broken|crash(es|ed|ing)?|regression|fails?|failing|incorrect|wrong)\b`)

// NotesFor ranks notes by the words they share with the request and by
// whether they describe the files the request leads to.
func (p *Project) NotesFor(query string, files []index.Hit, limit int) []NoteHit {
	words := map[string]bool{}
	for _, w := range lang.Words(query) {
		words[w] = true
	}
	df := map[string]int{}
	has := make([]map[string]float64, len(p.Notes))
	for i, n := range p.Notes {
		has[i] = map[string]float64{}
		for text, w := range map[string]float64{n.Body: 1, n.Title: 2.5, strings.Join(n.Terms, " "): 3} {
			for _, t := range lang.Words(text) {
				has[i][t] = math.Max(has[i][t], w)
			}
		}
		for t := range has[i] {
			df[t]++
		}
	}
	isBug := bugRE.MatchString(query)
	var out []NoteHit
	for i, n := range p.Notes {
		v := 0.0
		for w := range words {
			if s := has[i][w]; s > 0 {
				v += s * math.Log(1.5+float64(len(p.Notes))/float64(df[w]))
			}
		}
		for rank, h := range files {
			near := 1 / float64(1+rank)
			f := p.Ix.Files[h.File].Path
			if n.AnchoredIn(f) {
				v += 4 * near
			} else if len(n.Scope) > 0 && n.Covers(f) {
				v += 3 * near
			}
		}
		for _, o := range n.On {
			if o == "always" || (o == "bugfix" && isBug) {
				v += 10
			}
		}
		if v >= 1.5 {
			out = append(out, NoteHit{n, v, n.State(p.Ix)})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Score > out[b].Score })
	for i, h := range out {
		if i >= limit || h.Score < out[0].Score*0.25 {
			return out[:i]
		}
	}
	return out
}

func renderNote(h NoteHit, full bool) string {
	n := h.Note
	warn := ""
	switch h.State {
	case notes.BodyMoved:
		warn = "  [UNCHECKED: the code changed since this was written, so confirm it first]"
	case notes.SigChanged, notes.Gone:
		warn = "  [STALE: " + h.State.String() + ", so do not rely on this]"
	}
	body := strings.TrimSpace(n.Body)
	if !full {
		if r := []rune(strings.Join(strings.Fields(body), " ")); len(r) > 360 {
			body = string(r[:359]) + "…"
		} else {
			body = string(r)
		}
	}
	s := fmt.Sprintf("- %s: %s (%s)%s\n", n.Type, lang.Short(n.Title, 160), n.ID, warn)
	var about []string
	for _, a := range n.Anchors {
		about = append(about, a.Target)
	}
	if len(about) > 0 {
		s += "  about: " + some(about, 3) + "\n"
	}
	if body != "" {
		s += "  " + strings.ReplaceAll(body, "\n", "\n  ") + "\n"
	}
	return s
}

// Context is the answer to "where do I start?" for one request.
type Context struct {
	Text  string
	Files []string
	Notes []string // note ids shown
	Syms  []int    // symbols listed
}

// ContextBudget is how much Context prints when nobody says otherwise.
const ContextBudget = 1000

// searchDepth is how many files the ranking of symbols looks into.
const searchDepth = 60

// Seen is what one agent session was already given. It lets moorline send
// only what is new. A nil Seen means that nothing was sent yet.
type Seen struct {
	Notes  map[string]bool   `json:"notes"`
	Listed map[string]string `json:"listed"` // symbol -> the signature it was listed with
	Code   map[string]string `json:"code"`   // symbol -> hash of the text that was printed in full
}

// key names one symbol, also when overloads share its path and name.
func (p *Project) key(id int) string { return p.Ix.ID(id) + " " + p.Ix.Syms[id].SigHash }

func (s *Seen) listed(p *Project, id int) bool {
	return s != nil && s.Listed[p.key(id)] == p.Ix.Syms[id].SigHash
}

// printed compares the text itself and not its fingerprint, which leaves
// comments out: a new warning in a comment is something new to read.
func (s *Seen) printed(p *Project, id int, text string) bool {
	return s != nil && s.Code[p.key(id)] == textHash(text)
}

func textHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

func (s *Seen) note(id string) bool { return s != nil && s.Notes[id] }

// AddListed, AddCode and AddNotes record what was just sent.
func (s *Seen) AddListed(p *Project, ids []int) {
	if s.Listed == nil {
		s.Listed = map[string]string{}
	}
	for _, id := range ids {
		s.Listed[p.key(id)] = p.Ix.Syms[id].SigHash
	}
}

func (s *Seen) AddCode(r *Reading) {
	if s.Code == nil {
		s.Code = map[string]string{}
	}
	for k, h := range r.sent {
		s.Code[k] = h
	}
}

func (s *Seen) AddNotes(ids []string) {
	if s.Notes == nil {
		s.Notes = map[string]bool{}
	}
	for _, id := range ids {
		s.Notes[id] = true
	}
}

// Context packs the most useful facts for a request into a token budget.
func (p *Project) Context(query string, budget int, seen *Seen) *Context {
	hits := p.Ix.Search(query, index.Full, searchDepth)
	c := &Context{}
	var b strings.Builder

	first := true
	for _, h := range p.NotesFor(query, hits[:min(10, len(hits))], 6) {
		if seen.note(h.Note.ID) {
			continue
		}
		s := renderNote(h, false)
		if first {
			s = "Notes from this project:\n" + s
		}
		// Notes may take up to half; the rest is for code.
		if Tokens(b.String()+s) > budget/2 {
			continue
		}
		first = false
		b.WriteString(s)
		c.Notes = append(c.Notes, h.Note.ID)
	}
	if len(hits) == 0 {
		c.Text = b.String()
		return c
	}
	if s := p.areaLine(hits[0].File); Tokens(b.String()+s) <= budget/2 {
		b.WriteString(s)
	}
	l := p.listing(query, hits, budget-Tokens(b.String()), "Code most likely involved, best first:\n", seen, nil)
	b.WriteString(l.text)
	c.Text, c.Files, c.Syms = b.String(), l.files, l.syms
	return c
}

type listing struct {
	text  string
	files []string
	syms  []int
}

// symLine is one symbol in a list: where it is and how it is declared.
func symLine(s index.Sym) string {
	return fmt.Sprintf("  L%d-%d %s\n", s.Line, s.End, lang.Short(s.Sig, 110))
}

// listing names the symbols that fit a request best, grouped by file, within
// a budget. Symbols are chosen across the whole project and not a fixed
// number for each file: one file often holds most of what a request needs.
//
// Symbols in skip are left out. Those the session has seen in a list are only
// named.
func (p *Project) listing(query string, hits []index.Hit, budget int, title string, seen *Seen, skip map[int]bool) listing {
	near := hits[:0:0]
	for i, h := range hits {
		if i < 10 && h.Score >= hits[0].Score*0.2 {
			near = append(near, h)
		}
	}
	why := map[int]string{}
	for _, h := range near {
		if len(h.Why) > 0 {
			why[h.File] = "  (" + h.Why[0] + ")"
		}
	}
	head := func(f int) string { return p.Ix.Files[f].Path + why[f] + "\n" }

	// Paths come first: a file that is missing cannot be found, while a
	// symbol that is missing can be looked up.
	used := Tokens(title)
	picked := map[int][]int{}
	var order []int
	var l listing
	take := func(f int) bool {
		if _, ok := picked[f]; ok {
			return true
		}
		if t := Tokens(head(f)); used+t <= budget {
			used += t
			picked[f] = nil
			order = append(order, f)
			return true
		}
		return false
	}
	if len(near) == 0 || !take(near[0].File) {
		return l
	}
	ranked := p.Ix.Symbols(query, hits, 1)
	extras := p.extras(near)
	reserve := 0
	for _, h := range near {
		reserve += Tokens(head(h.File)) + Tokens(extras[h.File])
	}
	reserve = min(reserve, budget/3)
	var before []string
	for _, x := range ranked {
		if x.Score < ranked[0].Score*symFloor {
			break
		}
		if skip[x.Sym] {
			continue
		}
		s := p.Ix.Syms[x.Sym]
		if seen.listed(p, x.Sym) {
			if len(before) < 8 {
				before = append(before, s.Qual())
			}
			continue
		}
		t := Tokens(symLine(s))
		if used+t > budget-reserve || !take(s.File) {
			break
		}
		used += t
		picked[s.File] = append(picked[s.File], x.Sym)
		l.syms = append(l.syms, x.Sym)
	}
	for _, h := range near {
		if !take(h.File) {
			break
		}
	}
	for f, t := range extras {
		if _, ok := picked[f]; !ok || used+Tokens(t) > budget {
			delete(extras, f)
			continue
		}
		used += Tokens(t)
	}
	var b strings.Builder
	b.WriteString(title)
	for _, f := range order {
		b.WriteString(head(f))
		sort.Slice(picked[f], func(i, j int) bool { return p.Ix.Syms[picked[f][i]].Line < p.Ix.Syms[picked[f][j]].Line })
		for _, id := range picked[f] {
			b.WriteString(symLine(p.Ix.Syms[id]))
		}
		b.WriteString(extras[f])
		l.files = append(l.files, p.Ix.Files[f].Path)
	}
	if s := "Listed before, and still relevant: " + strings.Join(before, ", ") + "\n"; len(before) > 0 && used+Tokens(s) <= budget {
		b.WriteString(s)
	}
	l.text = b.String()
	return l
}

// symFloor leaves out symbols that fit far worse than the best one.
const symFloor = 0.04

// extras says, for the best files, which tests cover them and what usually
// changes with them.
func (p *Project) extras(near []index.Hit) map[int]string {
	out := map[int]string{}
	for _, h := range near[:min(3, len(near))] {
		var b strings.Builder
		if ts := p.testsFor(h.File); len(ts) > 0 {
			fmt.Fprintf(&b, "  tests: %s\n", strings.Join(ts[:min(2, len(ts))], ", "))
		}
		var with []string
		for _, pt := range p.Ix.Hist.Partners(p.Ix.Files[h.File].Path) {
			if i, ok := p.Ix.ByPath[pt.Path]; ok && !p.Ix.Files[i].Test && len(with) < 2 {
				with = append(with, fmt.Sprintf("%s (%d of %d commits)", pt.Path, pt.Shared, pt.Total))
			}
		}
		if len(with) > 0 {
			fmt.Fprintf(&b, "  usually changes with: %s\n", strings.Join(with, ", "))
		}
		out[h.File] = b.String()
	}
	return out
}

// testsFor lists tests that use a file, the strongest link first.
func (p *Project) testsFor(file int) []string {
	type t struct {
		path string
		w    float64
	}
	f := p.Ix.Files[file]
	if f.Test {
		return nil
	}
	stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
	seen := map[int]float64{}
	for u, w := range p.Ix.Users[file] {
		if p.Ix.Files[u].Test {
			seen[u] = w
		}
	}
	for i, g := range p.Ix.Files {
		if !g.Test || g.Lang != f.Lang {
			continue
		}
		b := strings.TrimSuffix(path.Base(g.Path), path.Ext(g.Path))
		if b == stem+"_test" || b == "test_"+stem || b == stem+".test" || b == stem+".spec" || b == stem+"Test" || b == stem+"Tests" {
			seen[i] += 100
		}
	}
	var ts []t
	for i, w := range seen {
		ts = append(ts, t{p.Ix.Files[i].Path, w})
	}
	sort.Slice(ts, func(i, j int) bool {
		if ts[i].w != ts[j].w {
			return ts[i].w > ts[j].w
		}
		return ts[i].path < ts[j].path
	})
	var out []string
	for _, x := range ts {
		out = append(out, x.path)
	}
	return out
}
