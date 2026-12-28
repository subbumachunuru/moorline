package work

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/notes"
)

// Find resolves what a person types to symbols or a file: "path#Symbol",
// "path", "Owner.Name" or "Name".
func (p *Project) Find(target string) (syms []int, file int, err error) {
	ix := p.Ix
	target = strings.TrimPrefix(target, "./")
	name := target
	inFile := -1
	if f, s, ok := strings.Cut(target, "#"); ok {
		i, found := ix.ByPath[f]
		if !found {
			return nil, -1, fmt.Errorf("no indexed file %s", f)
		}
		inFile, name = i, s
	} else if i, ok := ix.ByPath[target]; ok {
		return ix.SymbolsOf(i), i, nil
	}
	last := name[strings.LastIndexByte(name, '.')+1:]
	for _, id := range ix.Named(last) {
		s := ix.Syms[id]
		if inFile >= 0 && s.File != inFile {
			continue
		}
		if s.Qual() == name || last == name || strings.HasSuffix(s.Qual(), "."+name) {
			syms = append(syms, id)
		}
	}
	if len(syms) == 0 {
		var like []string
		for i, f := range ix.Files {
			if path.Base(f.Path) == target {
				like = append(like, ix.Files[i].Path)
			}
		}
		if len(like) == 1 {
			i := ix.ByPath[like[0]]
			return ix.SymbolsOf(i), i, nil
		}
		hint := ""
		if len(like) > 0 {
			hint = ": did you mean " + strings.Join(like[:min(4, len(like))], ", ") + "?"
		}
		return nil, -1, fmt.Errorf("nothing here is called %q%s", target, hint)
	}
	return syms, -1, nil
}

// Caller is a symbol, or a file's top-level code, that a change can reach.
type Caller struct {
	ID    string `json:"id"`
	Line  int    `json:"line,omitempty"`
	Depth int    `json:"depth"`
	Sure  bool   `json:"sure"`
	Test  bool   `json:"test,omitempty"`
}

// Callers walks the uses of some symbols, nearest first.
func (p *Project) Callers(syms []int, depth int) []Caller {
	ix := p.Ix
	sure := map[int]bool{}
	seen := map[int]bool{}
	for _, s := range syms {
		seen[s], sure[s] = true, true
	}
	var out []Caller
	files := map[int]bool{}
	level := syms
	for d := 1; d <= depth && len(level) > 0; d++ {
		var next []int
		for _, s := range level {
			for _, fi := range ix.FileIn[s] {
				if !files[fi] && fi != ix.Syms[s].File {
					files[fi] = true
					out = append(out, Caller{ID: ix.Files[fi].Path, Depth: d, Sure: sure[s], Test: ix.Files[fi].Test})
				}
			}
			for _, e := range ix.In[s] {
				if ok := e.Sure && sure[s]; ok {
					sure[e.To] = true
				}
				if !seen[e.To] {
					seen[e.To] = true
					next = append(next, e.To)
				}
			}
		}
		for _, id := range next {
			out = append(out, Caller{ix.ID(id), ix.Syms[id].Line, d, sure[id], ix.Files[ix.Syms[id].File].Test})
		}
		level = next
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Depth != out[b].Depth {
			return out[a].Depth < out[b].Depth
		}
		if out[a].Sure != out[b].Sure {
			return out[a].Sure
		}
		return out[a].ID < out[b].ID
	})
	return out
}

// Impact is what a change to some code would reach.
type Impact struct {
	Targets []string `json:"targets"`
	Callers []Caller `json:"callers"`
	Maybe   []string `json:"maybe"` // code that uses the name, when no caller is known
	Tests   []string `json:"tests"`
	With    []string `json:"changes_with"`
	Notes   []string `json:"notes"`
	notes   []NoteHit
}

// Impact reports callers, tests, files that usually change too, and notes.
func (p *Project) Impact(targets []string, depth int) (*Impact, error) {
	im := &Impact{}
	var syms []int
	files := map[int]bool{}
	for _, t := range targets {
		ss, f, err := p.Find(t)
		if err != nil {
			return nil, err
		}
		if f >= 0 {
			files[f] = true
			im.Targets = append(im.Targets, p.Ix.Files[f].Path)
		}
		for _, s := range ss {
			if id := p.Ix.ID(s); f < 0 && (len(im.Targets) == 0 || im.Targets[len(im.Targets)-1] != id) {
				im.Targets = append(im.Targets, id) // overloads share one id
			}
			files[p.Ix.Syms[s].File] = true
		}
		syms = append(syms, ss...)
	}
	tests := map[string]bool{}
	for _, c := range p.Callers(syms, depth) {
		if c.Test {
			f, _, _ := strings.Cut(c.ID, "#")
			tests[f] = true
			continue
		}
		im.Callers = append(im.Callers, c)
	}
	if len(im.Callers) == 0 && len(tests) == 0 {
		im.Maybe = p.mentions(syms)
	}
	var paths []string
	for f := range files {
		paths = append(paths, p.Ix.Files[f].Path)
		if len(tests) == 0 {
			for _, t := range p.testsFor(f) {
				tests[t] = true
			}
		}
	}
	sort.Strings(paths)
	for t := range tests {
		im.Tests = append(im.Tests, t)
	}
	sort.Strings(im.Tests)
	for _, f := range paths {
		for _, pt := range p.Ix.Hist.Partners(f) {
			if i, ok := p.Ix.ByPath[pt.Path]; ok && !files[i] && len(im.With) < 6 {
				im.With = append(im.With, fmt.Sprintf("%s (%d of %d commits)", pt.Path, pt.Shared, pt.Total))
			}
		}
	}
	for _, n := range p.Notes {
		for _, f := range paths {
			if n.AnchoredIn(f) || (len(n.Scope) > 0 && n.Covers(f)) {
				im.Notes = append(im.Notes, n.ID)
				im.notes = append(im.notes, NoteHit{n, 0, n.State(p.Ix)})
				break
			}
		}
	}
	return im, nil
}

// mentions lists code that uses the same names on values whose type is
// unknown. It is a lead to follow, not an answer.
func (p *Project) mentions(syms []int) []string {
	names, self := map[string]string{}, map[string]bool{}
	for _, s := range syms {
		names[p.Ix.Syms[s].Name] = p.Ix.Files[p.Ix.Syms[s].File].Lang
		self[p.Ix.ID(s)] = true
	}
	var out []string
	for i := range p.Ix.Syms {
		for _, r := range p.Ix.Syms[i].Refs {
			if l, ok := names[r.Name]; ok && r.Qual != "" && p.Ix.Files[p.Ix.Syms[i].File].Lang == l && !self[p.Ix.ID(i)] {
				out = append(out, p.Ix.ID(i))
				break
			}
		}
	}
	return out
}

// Text renders an impact report.
func (im *Impact) Text() string {
	var b strings.Builder
	t := im.Targets
	if len(t) > 5 {
		t = append(append([]string(nil), t[:5]...), fmt.Sprintf("and %d more", len(im.Targets)-5))
	}
	fmt.Fprintf(&b, "Changing %s\n", strings.Join(t, ", "))
	if len(im.Maybe) > 0 {
		fmt.Fprintf(&b, "No certain callers. Code that uses the same name, so check it: %s\n", some(im.Maybe, 12))
	} else if len(im.Callers) == 0 {
		b.WriteString("Used by: nothing moorline can see. Reflection, config and dynamic calls are invisible to it.\n")
	} else {
		fmt.Fprintf(&b, "Used by %d:\n", len(im.Callers))
		for i, c := range im.Callers {
			if i == 30 {
				fmt.Fprintf(&b, "  and %d more\n", len(im.Callers)-30)
				break
			}
			tag := ""
			if c.Depth > 1 {
				tag = fmt.Sprintf("  (%d steps away)", c.Depth)
			}
			if !c.Sure {
				tag += "  (likely, matched by method name)"
			}
			id := c.ID
			if c.Line > 0 {
				id += fmt.Sprintf(" L%d", c.Line)
			}
			fmt.Fprintf(&b, "  %s%s\n", id, tag)
		}
	}
	if len(im.Tests) > 0 {
		b.WriteString("Tests to run:\n")
		for i, t := range im.Tests {
			if i == 12 {
				fmt.Fprintf(&b, "  and %d more\n", len(im.Tests)-12)
				break
			}
			b.WriteString("  " + t + "\n")
		}
	} else {
		b.WriteString("Tests to run: none found that use this.\n")
	}
	if len(im.With) > 0 {
		b.WriteString("Usually changes with:\n  " + strings.Join(im.With, "\n  ") + "\n")
	}
	if len(im.notes) > 0 {
		b.WriteString("Notes:\n")
		for _, h := range im.notes {
			b.WriteString(renderNote(h, false))
		}
	}
	return b.String()
}

// Show prints one symbol's source with its notes and direct uses, so nobody
// has to open the whole file for it.
func (p *Project) Show(target string) (string, error) {
	syms, f, err := p.Find(target)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if f >= 0 {
		file := p.Ix.Files[f]
		fmt.Fprintf(&b, "%s  %d lines, %d symbols\n", file.Path, file.Lines, len(syms))
		for _, id := range syms {
			s := p.Ix.Syms[id]
			fmt.Fprintf(&b, "  L%d-%d %s\n", s.Line, s.End, s.Sig)
		}
		for _, n := range p.Notes {
			if n.AnchoredIn(file.Path) {
				b.WriteString(renderNote(NoteHit{n, 0, n.State(p.Ix)}, false))
			}
		}
		return HideSecrets(b.String()), nil
	}
	if len(syms) > 4 {
		fmt.Fprintf(&b, "%d symbols match. Name one of them:\n", len(syms))
		for _, id := range syms {
			fmt.Fprintf(&b, "  %s\n", p.Ix.ID(id))
		}
		return HideSecrets(b.String()), nil
	}
	for _, id := range syms {
		s := p.Ix.Syms[id]
		src, err := p.File(p.Ix.Path(id))
		if err != nil {
			return "", err
		}
		lines := strings.Split(string(src), "\n")
		fmt.Fprintf(&b, "%s L%d-%d\n", p.Ix.ID(id), s.Line, s.End)
		end := min(s.End, len(lines))
		for i := s.Line; i <= end; i++ {
			if i-s.Line >= 200 {
				fmt.Fprintf(&b, "... %d more lines\n", end-i+1)
				break
			}
			b.WriteString(lines[i-1] + "\n")
		}
		var used []string
		for _, c := range p.Callers([]int{id}, 1) {
			used = append(used, c.ID)
		}
		if len(used) > 8 {
			used = append(used[:8], fmt.Sprintf("and %d more", len(used)-8))
		}
		if len(used) > 0 {
			fmt.Fprintf(&b, "used by: %s\n", strings.Join(used, ", "))
		}
		for _, n := range p.Notes {
			for _, a := range n.Anchors {
				if a.Target == p.Ix.ID(id) || a.Target == p.Ix.Path(id) {
					b.WriteString(renderNote(NoteHit{n, 0, n.State(p.Ix)}, true))
					break
				}
			}
		}
		b.WriteString("\n")
	}
	return HideSecrets(b.String()), nil
}

// StaleNotes lists notes whose code is no longer what it was.
func (p *Project) StaleNotes() []NoteHit {
	var out []NoteHit
	for _, n := range p.Notes {
		if st := n.State(p.Ix); st != notes.Fresh {
			out = append(out, NoteHit{n, 0, st})
		}
	}
	return out
}
