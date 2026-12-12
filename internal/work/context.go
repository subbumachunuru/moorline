package work

import (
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
	s := fmt.Sprintf("- %s: %s (%s)%s\n", n.Type, n.Title, n.ID, warn)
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
}

// Context packs the most useful facts for a request into a token budget.
// skipNotes holds notes the session has already seen.
func (p *Project) Context(query string, budget int, skipNotes map[string]bool) *Context {
	hits := p.Ix.Search(query, index.Full, 10)
	c := &Context{}
	var b strings.Builder
	room := func(s string) bool { return Tokens(b.String()+s) <= budget }

	first := true
	for _, h := range p.NotesFor(query, hits, 6) {
		if skipNotes[h.Note.ID] {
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

	for i, h := range hits {
		if h.Score < hits[0].Score*0.2 {
			break
		}
		s := ""
		if i == 0 {
			s = "Code most likely involved, best first:\n"
		}
		s += p.renderFile(h, query, i < 4)
		if !room(s) {
			if s = fmt.Sprintf("%s\n", p.Ix.Files[h.File].Path); i == 0 || !room(s) {
				break
			}
		}
		b.WriteString(s)
		c.Files = append(c.Files, p.Ix.Files[h.File].Path)
	}
	c.Text = b.String()
	return c
}

func (p *Project) renderFile(h index.Hit, query string, detail bool) string {
	f := p.Ix.Files[h.File]
	var b strings.Builder
	fmt.Fprintf(&b, "%s", f.Path)
	if len(h.Why) > 0 {
		fmt.Fprintf(&b, "  (%s)", strings.Join(h.Why[:min(2, len(h.Why))], "; "))
	}
	b.WriteString("\n")
	n := 2
	if detail {
		n = 4
	}
	for _, id := range p.Ix.BestSymbols(h.File, query, n) {
		s := p.Ix.Syms[id]
		fmt.Fprintf(&b, "  L%d-%d %s\n", s.Line, s.End, s.Sig)
	}
	if !detail {
		return b.String()
	}
	if ts := p.testsFor(h.File); len(ts) > 0 {
		fmt.Fprintf(&b, "  tests: %s\n", strings.Join(ts[:min(3, len(ts))], ", "))
	}
	var with []string
	for _, pt := range p.Ix.Hist.Partners(f.Path) {
		if i, ok := p.Ix.ByPath[pt.Path]; ok && !p.Ix.Files[i].Test && len(with) < 3 {
			with = append(with, fmt.Sprintf("%s (%d of %d commits)", pt.Path, pt.Shared, pt.Total))
		}
	}
	if len(with) > 0 {
		fmt.Fprintf(&b, "  usually changes with: %s\n", strings.Join(with, ", "))
	}
	return b.String()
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
