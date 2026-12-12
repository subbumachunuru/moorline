package work

import (
	"fmt"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// Finding is one thing a change should still deal with.
type Finding struct {
	Level string `json:"level"` // error, warn or info
	Kind  string `json:"kind"`
	Path  string `json:"path,omitempty"`
	Line  int    `json:"line,omitempty"`
	Text  string `json:"text"`
	Note  string `json:"note,omitempty"`
}

func (f Finding) String() string {
	at := ""
	if f.Path != "" {
		at = f.Path
		if f.Line > 0 {
			at += fmt.Sprintf(":%d", f.Line)
		}
		at += ": "
	}
	return fmt.Sprintf("%-5s %s%s", f.Level, at, f.Text)
}

// Key identifies a finding across edits, when line numbers shift.
func (f Finding) Key() string { return f.Kind + "|" + f.Path + "|" + f.Text }

// Check reviews everything that changed since base. With a path, it looks at
// that file alone and leaves out checks that need the whole change.
func (p *Project) Check(base, onlyPath string) ([]Finding, error) {
	keep := func(f string) bool { return onlyPath == "" || f == onlyPath }
	d, err := Between(p.Repo, base, "", keep)
	if err != nil {
		return nil, err
	}
	added, err := p.Repo.Added(base)
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	for _, f := range d.Files {
		changed[f] = true
	}
	var out []Finding
	add := func(f Finding) { out = append(out, f) }

	for _, n := range p.Notes {
		for _, f := range d.Files {
			if !n.Covers(f) {
				continue
			}
			for _, re := range n.Forbid {
				for _, l := range added[f] {
					if re.MatchString(l.Text) {
						add(Finding{n.Severity, "rule", f, l.N, n.Title + " (rule " + n.ID + ")", n.ID})
					}
				}
			}
		}
		if onlyPath == "" {
			out = append(out, missingPartner(n, d.Files)...)
		}
	}

	byID := map[string]Change{}
	for _, c := range d.Symbols {
		byID[c.ID()] = c
	}
	out = append(out, p.brokenCallers(base, d, changed)...)
	out = append(out, p.copies(d)...)

	for _, n := range p.Notes {
		for _, a := range n.Anchors {
			path, sym, _ := strings.Cut(a.Target, "#")
			st, at := a.Check(p.Ix)
			_, touched := byID[a.Target]
			touched = touched || (sym == "" && changed[path])
			if !touched || st == notes.Fresh || st == notes.Unverified {
				continue
			}
			text := fmt.Sprintf("note %q describes %s (%s). If it is still true, run: moor note verify %s. If not, edit it.", n.Title, a.Target, st, n.ID)
			if st == notes.Moved {
				text = fmt.Sprintf("note %q describes code that moved to %s. Run: moor note verify %s", n.Title, at, n.ID)
			}
			add(Finding{"warn", "stale-note", path, 0, text, n.ID})
		}
	}

	if onlyPath == "" {
		out = append(out, p.forgotten(d.Files, changed)...)
		for _, e := range p.NoteErrs {
			add(Finding{Level: "error", Kind: "bad-note", Text: e.Error()})
		}
	}
	rank := map[string]int{"error": 0, "warn": 1, "info": 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Level] < rank[out[j].Level] })
	return out, nil
}

func missingPartner(n *notes.Note, files []string) []Finding {
	if len(n.Require) == 0 {
		return nil
	}
	trigger := ""
	for _, f := range files {
		if n.Covers(f) {
			trigger = f
			break
		}
	}
	if trigger == "" {
		return nil
	}
	var out []Finding
	for _, want := range n.Require {
		met := false
		for _, f := range files {
			met = met || notes.Glob(want, f)
		}
		if !met {
			out = append(out, Finding{n.Severity, "require", trigger, 0,
				fmt.Sprintf("changed, but %s was not: %s (rule %s)", want, n.Title, n.ID), n.ID})
		}
	}
	return out
}

// brokenCallers finds code outside the change that uses something whose
// signature changed or that was removed.
func (p *Project) brokenCallers(base string, d *Delta, changed map[string]bool) []Finding {
	var out []Finding
	for _, c := range d.Symbols {
		if lang.IsTest(c.Path) {
			continue
		}
		switch c.Kind {
		case Signature:
			i, ok := p.Ix.ByPath[c.Path]
			if !ok {
				continue
			}
			var ids []int
			for _, id := range p.Ix.SymbolsOf(i) {
				if s := p.Ix.Syms[id]; s.Qual() == c.Sym && (s.Kind == "func" || s.Kind == "method") {
					ids = append(ids, id)
				}
			}
			var left []string
			for _, u := range p.Callers(ids, 1) {
				f, _, _ := strings.Cut(u.ID, "#")
				if !changed[f] && u.Sure {
					left = append(left, u.ID)
				}
			}
			if len(left) > 0 {
				out = append(out, Finding{"warn", "callers", c.Path, p.Ix.Syms[ids[0]].Line,
					fmt.Sprintf("the signature of %s changed. Not updated: %s", c.Sym, some(left, 5)), ""})
			}
		case Removed:
			name := c.Sym[strings.LastIndexByte(c.Sym, '.')+1:]
			if len(name) < 4 || len(p.Ix.Named(name)) > 0 {
				continue // another definition may serve the remaining uses
			}
			var left []string
			for _, f := range p.Ix.Files {
				if f.Lang != p.langOf(c.Path) {
					continue
				}
				for k := range f.Symbols {
					if usesName(f.Symbols[k].Refs, name, c) {
						left = append(left, f.Path+"#"+f.Symbols[k].Qual())
					}
				}
				if usesName(f.Refs, name, c) {
					left = append(left, f.Path)
				}
			}
			if len(left) > 0 {
				out = append(out, Finding{"warn", "callers", c.Path, 0,
					fmt.Sprintf("%s was removed, but its name is still used by: %s", c.Sym, some(left, 5)), ""})
			}
		}
	}
	return out
}

// usesName is strict about bare names: a removed method cannot be what a
// bare name refers to, and a removed function is not what x.name refers to
// unless x could be a module.
func usesName(refs []lang.Ref, name string, c Change) bool {
	method := strings.Contains(c.Sym, ".")
	for _, r := range refs {
		if r.Name == name && (!method || r.Qual != "") {
			return true
		}
	}
	return false
}

func (p *Project) langOf(path string) string { return lang.Detect(path) }

func some(l []string, n int) string {
	if len(l) > n {
		return strings.Join(l[:n], ", ") + fmt.Sprintf(" and %d more", len(l)-n)
	}
	return strings.Join(l, ", ")
}

// copies flags new functions that closely repeat existing ones.
func (p *Project) copies(d *Delta) []Finding {
	fresh := map[string]bool{}
	for _, c := range d.Symbols {
		if c.Kind == Added {
			fresh[c.ID()] = true
		}
	}
	var out []Finding
	for _, c := range d.Symbols {
		i, ok := p.Ix.ByPath[c.Path]
		if c.Kind != Added || !ok || p.Ix.Files[i].Test {
			continue
		}
		for _, id := range p.Ix.SymbolsOf(i) {
			s := p.Ix.Syms[id]
			if s.Qual() != c.Sym || len(s.Shape) == 0 || (s.Kind != "func" && s.Kind != "method") {
				continue
			}
			best, at := 0.0, -1
			for j := range p.Ix.Syms {
				o := p.Ix.Syms[j]
				if j == id || p.Ix.Files[o.File].Test || fresh[p.Ix.ID(j)] || (o.Kind != "func" && o.Kind != "method") {
					continue
				}
				if v := lang.Similarity(s.Symbol, o.Symbol); v > best {
					best, at = v, j
				}
			}
			if best >= 0.6 {
				out = append(out, Finding{"warn", "copy", c.Path, s.Line,
					fmt.Sprintf("new %s is about %d%% the same as %s. Extend that one, or share the common part.", c.Sym, int(best*100), p.Ix.ID(at)), ""})
			}
		}
	}
	return out
}

// forgotten names files that nearly always change with the ones that did.
func (p *Project) forgotten(files []string, changed map[string]bool) []Finding {
	var out []Finding
	told := map[string]bool{}
	for _, f := range files {
		for _, pt := range p.Ix.Hist.Partners(f) {
			if _, exists := p.Ix.ByPath[pt.Path]; !exists || changed[pt.Path] || told[pt.Path] ||
				pt.Total < 5 || pt.Shared*10 < pt.Total*7 {
				continue
			}
			told[pt.Path] = true
			out = append(out, Finding{"info", "partner", f, 0,
				fmt.Sprintf("usually changes with %s (%d of %d commits), which is untouched", pt.Path, pt.Shared, pt.Total), ""})
		}
	}
	return out
}
