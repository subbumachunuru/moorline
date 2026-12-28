package work

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Reading is the code a request needs, and nothing else.
type Reading struct {
	Text  string
	Full  []int // symbols printed whole
	Part  []int // symbols printed in part
	Syms  []int // symbols named with their signature only
	Again []int // symbols left out, because the session has them already

	sent map[string]string // what was printed in full, for Seen
}

// ReadBudget is how much Read prints when nobody says otherwise.
const ReadBudget = 4000

// Read prints the functions a request is most likely about, in full, and
// names what is around them. Long functions are cut down to the lines that
// matter. Code the session has already seen, and that did not change since,
// is named and not printed again.
func (p *Project) Read(query string, budget int, seen *Seen) *Reading {
	r := &Reading{sent: map[string]string{}}
	hits := p.Ix.Search(query, index.Full, searchDepth)
	if len(hits) == 0 {
		return r
	}
	ranked := p.Ix.Symbols(query, hits, 0)
	files := map[int][]string{}
	lines := func(f int) []string {
		l, ok := files[f]
		if !ok {
			if b, err := p.File(p.Ix.Files[f].Path); err == nil {
				l = strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
			}
			files[f] = l
		}
		return l
	}
	words := map[string]bool{}
	for _, w := range lang.Words(query) {
		words[w] = true
	}

	var b strings.Builder
	room := budget * 3 / 4 // the rest names what is around it
	again := 0
	if seen != nil && len(seen.Code) > 0 {
		again = max(budget/8, 60) // to name what is not repeated
		room = min(room, budget-again-budget/8)
	}
	done := map[int]bool{}
	type span struct{ from, to int }
	covered := map[int][]span{}
	misfits := 0
	for _, x := range ranked {
		if x.Score < ranked[0].Score*symFloor || misfits == 6 {
			break
		}
		s := p.Ix.Syms[x.Sym]
		inside := false
		for _, c := range covered[s.File] {
			inside = inside || s.Line <= c.to && c.from <= s.End
		}
		if inside {
			continue
		}
		src := lines(s.File)
		if s.Line < 1 || s.Line > len(src) {
			continue
		}
		body := src[s.Line-1 : min(max(s.End, s.Line), len(src))]
		if (s.Kind == "class" || s.Kind == "type") && len(body) > 40 {
			continue // its methods stand for themselves
		}
		raw := strings.Join(body, "\n")
		if seen.printed(p, x.Sym, raw) {
			done[x.Sym] = true
			r.Again = append(r.Again, x.Sym)
			covered[s.File] = append(covered[s.File], span{s.Line, s.End})
			continue
		}
		// Before anything is cut: half a key is a leak too.
		text, whole := HideSecrets(raw), true
		if Tokens(text) > budget/4 {
			text, whole = excerpt(strings.Split(text, "\n"), s.Line, words), false
		}
		head := fmt.Sprintf("%s L%d-%d", p.Ix.ID(x.Sym), s.Line, s.End)
		if seen != nil && seen.Code[p.key(x.Sym)] != "" {
			head += "  (changed since you last saw it)"
		}
		if !whole {
			head += "  (in part)"
		}
		text = head + "\n" + text + "\n\n"
		if Tokens(b.String()+text) > room {
			misfits++ // a smaller one may still fit
			continue
		}
		b.WriteString(text)
		done[x.Sym] = true
		covered[s.File] = append(covered[s.File], span{s.Line, s.End})
		if whole {
			r.Full = append(r.Full, x.Sym)
			r.sent[p.key(x.Sym)] = textHash(raw)
		} else {
			r.Part = append(r.Part, x.Sym)
		}
	}
	if len(r.Again) > 0 {
		names := "Printed earlier in this session, and unchanged since (ask again with fresh if you cannot see it):\n"
		for i, id := range r.Again {
			l := fmt.Sprintf("  %s L%d-%d\n", p.Ix.ID(id), p.Ix.Syms[id].Line, p.Ix.Syms[id].End)
			if i == 12 || Tokens(names+l) > again-8 {
				names += fmt.Sprintf("  and %d more\n", len(r.Again)-i)
				break
			}
			names += l
		}
		b.WriteString(names)
	}
	left := func() int { return budget - Tokens(b.String()) }
	if s := p.around(append(append([]int(nil), r.Full...), r.Part...), done, min(budget/8, left())); s != "" {
		b.WriteString(s)
	}
	// Whatever was not printed is named, so that nothing is missing silently.
	l := p.listing(query, hits, left(), "Not printed, but it may matter (moor show <path>#<name> prints one):\n", nil, done)
	b.WriteString(l.text)
	r.Syms = l.syms
	r.Text = b.String()
	return r
}

// around names the direct callers of the printed code, and what it calls.
func (p *Project) around(printed []int, skip map[int]bool, budget int) string {
	const title = "Around it:\n"
	var b strings.Builder
	for _, id := range printed[:min(6, len(printed))] {
		var in, out []string
		for _, c := range p.Callers([]int{id}, 1) {
			if !c.Test && len(in) < 4 {
				in = append(in, c.ID)
			}
		}
		for _, e := range p.Ix.Out[id] {
			if !skip[e.To] && e.Sure && len(out) < 4 && !has(out, p.Ix.ID(e.To)) {
				out = append(out, p.Ix.ID(e.To))
			}
		}
		s := ""
		if len(in) > 0 {
			s += "  used by: " + strings.Join(in, ", ") + "\n"
		}
		if len(out) > 0 {
			s += "  uses: " + strings.Join(out, ", ") + "\n"
		}
		if s == "" {
			continue
		}
		s = p.Ix.Syms[id].Qual() + "\n" + s
		if Tokens(title+b.String()+s) > budget {
			break
		}
		b.WriteString(s)
	}
	if b.Len() == 0 {
		return ""
	}
	return title + b.String()
}

var leavesRE = regexp.MustCompile(`^\s*(return|throw|raise|panic|yield)\b`)

// excerpt keeps the start of a long function, the lines that share words
// with the request, and where it leaves. It says how much it left out.
func excerpt(body []string, first int, words map[string]bool) string {
	keep := make([]bool, len(body))
	near := func(i, by int) {
		for j := max(0, i-by); j <= min(len(body)-1, i+by); j++ {
			keep[j] = true
		}
	}
	near(0, 3)
	near(len(body)-1, 1)
	for i, l := range body {
		hit := false
		for _, w := range lang.Words(l) {
			hit = hit || words[w]
		}
		if hit {
			near(i, 2)
		} else if leavesRE.MatchString(l) {
			near(i, 0)
		}
	}
	var b strings.Builder
	kept := 0
	for i := 0; i < len(body); i++ {
		if keep[i] && kept < 60 {
			b.WriteString(body[i] + "\n")
			kept++
			continue
		}
		j := i
		for j < len(body) && (!keep[j] || kept >= 60) {
			j++
		}
		fmt.Fprintf(&b, "... L%d-%d left out\n", first+i, first+j-1)
		i = j - 1
	}
	return strings.TrimSuffix(b.String(), "\n")
}
