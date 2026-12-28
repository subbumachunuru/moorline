package work

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// AreaInfo is one part of the project. The facts come from the code each
// time, so they are always true; only the summary is written by somebody.
type AreaInfo struct {
	Path    string   `json:"path"`
	Files   int      `json:"files"`
	Lines   int      `json:"lines"`
	Summary string   `json:"summary"`
	State   string   `json:"state"` // fresh, stale or missing
	Entry   []string `json:"entry_points"`
	Uses    []string `json:"uses"`
	UsedBy  []string `json:"used_by"`
	Fixes   []string `json:"past_fixes"`
	Notes   []string `json:"notes"`
}

// AreaList names every area, the largest first, without the costly facts.
func (p *Project) AreaList() []AreaInfo {
	var out []AreaInfo
	for d, files := range p.Ix.Areas() {
		a := AreaInfo{Path: d, Files: len(files)}
		for _, i := range files {
			a.Lines += p.Ix.Files[i].Lines
		}
		a.Summary, a.State = p.summary(d)
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Lines > out[j].Lines || out[i].Lines == out[j].Lines && out[i].Path < out[j].Path
	})
	return out
}

func (p *Project) summary(dir string) (text, state string) {
	n := p.Areas[dir]
	if n == nil {
		return "", "missing"
	}
	if n.State(p.Ix) != notes.Fresh {
		return HideSecrets(n.Body), "stale"
	}
	return HideSecrets(n.Body), "fresh"
}

// AreaPage describes one area. The target may be a folder or a file in it.
func (p *Project) AreaPage(target string) (*AreaInfo, error) {
	ix := p.Ix
	dir := path.Clean(strings.TrimPrefix(target, "./"))
	if i, ok := ix.ByPath[dir]; ok {
		dir = ix.AreaOf(i)
	}
	files, ok := ix.Areas()[dir]
	if !ok {
		var near []string
		for d := range ix.Areas() {
			if strings.HasPrefix(d, dir+"/") || strings.HasPrefix(dir, d+"/") {
				near = append(near, d)
			}
		}
		sort.Strings(near)
		if len(near) > 0 {
			return nil, fmt.Errorf("%s is not an area by itself: try %s", target, some(near, 6))
		}
		return nil, fmt.Errorf("there is no area %s: moor area lists them", target)
	}
	a := &AreaInfo{Path: dir, Files: len(files)}
	a.Summary, a.State = p.summary(dir)
	in := map[int]bool{}
	for _, i := range files {
		in[i] = true
		a.Lines += ix.Files[i].Lines
	}
	type entry struct{ id, users int }
	var es []entry
	uses, usedBy := map[string]int{}, map[string]int{}
	seen := map[string]bool{}
	var fixes []string
	for _, i := range files {
		for _, id := range ix.SymbolsOf(i) {
			s := ix.Syms[id]
			from := map[int]bool{}
			for _, e := range ix.In[id] {
				if f := ix.Syms[e.To].File; e.Sure && !in[f] && !ix.Files[f].Test {
					from[f] = true
				}
			}
			for _, f := range ix.FileIn[id] {
				if !in[f] && !ix.Files[f].Test {
					from[f] = true
				}
			}
			for f := range from {
				if d := ix.AreaOf(f); d != "" {
					usedBy[d]++
				}
			}
			for _, e := range ix.Out[id] {
				if f := ix.Syms[e.To].File; e.Sure && !in[f] {
					if d := ix.AreaOf(f); d != "" {
						uses[d]++
					}
				}
			}
			// main is where a program starts, though nothing calls it.
			if main := s.Name == "main" && s.Kind == "func"; main || len(from) > 0 && index.Public(ix.Files[i].Lang, s.Symbol) {
				es = append(es, entry{id, len(from)})
			}
		}
		for _, f := range ix.Hist.Fixes[ix.Files[i].Path] {
			if !seen[f] {
				seen[f] = true
				fixes = append(fixes, f)
			}
		}
	}
	sort.Slice(es, func(i, j int) bool {
		return es[i].users > es[j].users || es[i].users == es[j].users && es[i].id < es[j].id
	})
	for _, e := range es[:min(8, len(es))] {
		s := ix.Syms[e.id]
		a.Entry = append(a.Entry, fmt.Sprintf("%s L%d %s", ix.Path(e.id), s.Line, lang.Short(s.Sig, 100)))
	}
	if len(es) == 0 { // nothing here is used from outside: name the largest files
		sort.Slice(files, func(i, j int) bool { return ix.Files[files[i]].Lines > ix.Files[files[j]].Lines })
		for _, i := range files[:min(4, len(files))] {
			a.Entry = append(a.Entry, ix.Files[i].Path)
		}
	}
	a.Uses, a.UsedBy = byCount(uses), byCount(usedBy)
	a.Fixes = fixes[:min(4, len(fixes))]
	for _, n := range p.Notes {
		for i := range in {
			if f := ix.Files[i].Path; n.AnchoredIn(f) || len(n.Scope) > 0 && n.Covers(f) {
				a.Notes = append(a.Notes, n.Type+": "+lang.Short(n.Title, 160)+" ("+n.ID+")")
				break
			}
		}
	}
	return a, nil
}

func byCount(m map[string]int) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return m[ks[i]] > m[ks[j]] || m[ks[i]] == m[ks[j]] && ks[i] < ks[j] })
	return ks
}

// Text renders an area page.
func (a *AreaInfo) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %d files, %d lines\n", a.Path, a.Files, a.Lines)
	switch a.State {
	case "missing":
		b.WriteString("No summary yet. Write one with: moor area " + a.Path + " --save \"<what it is for, how it is built, what to watch out for>\"\n")
	case "stale":
		b.WriteString("[STALE: files or public names changed since this was written, so check it]\n" + a.Summary + "\n")
	default:
		b.WriteString(a.Summary + "\n")
	}
	part := func(title string, l []string, sep string, max int) {
		if len(l) > 0 {
			more := ""
			if len(l) > max {
				more = fmt.Sprintf("%sand %d more", sep, len(l)-max)
				l = l[:max]
			}
			b.WriteString(title + strings.Join(l, sep) + more + "\n")
		}
	}
	part("Used from outside:\n  ", a.Entry, "\n  ", 8)
	part("Uses: ", a.Uses, ", ", 8)
	part("Used by: ", a.UsedBy, ", ", 8)
	part("Bugs fixed here:\n  ", a.Fixes, "\n  ", 4)
	part("Notes:\n  ", a.Notes, "\n  ", 8)
	return b.String()
}

// AreaNote makes the note that holds an area's summary, or the one that
// replaces it. Two folders can give the same id, and then the path decides.
func (p *Project) AreaNote(dir, body string) *notes.Note {
	id := "area-" + notes.Slug(dir)
	if dir == "." {
		id = "area-top"
	}
	if old := p.Areas[dir]; old != nil {
		id = old.ID
	} else if id == "area-" || notes.Exists(p.Repo.Root, id) {
		h := sha256.Sum256([]byte(dir))
		id = strings.TrimSuffix(id, "-") + "-" + hex.EncodeToString(h[:4])
	}
	return &notes.Note{ID: id, Type: notes.Area, Severity: "warn", Title: "What " + dir + " is for", Body: strings.TrimSpace(body),
		Anchors: []notes.Anchor{{Target: dir + "/"}}}
}

// areaLine says in one line what the area of a file is for.
func (p *Project) areaLine(file int) string {
	if len(p.Areas) == 0 {
		return ""
	}
	d := p.Ix.AreaOf(file)
	text, state := p.summary(d)
	if state != "fresh" {
		return ""
	}
	return fmt.Sprintf("Area %s: %s (more: moor area %s)\n", d, lang.Short(firstSentence(text), 160), d)
}

func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for i := 0; i+1 < len(s); i++ {
		if (s[i] == '.' || s[i] == '!' || s[i] == '?') && s[i+1] == ' ' {
			return s[:i+1]
		}
	}
	return s
}
