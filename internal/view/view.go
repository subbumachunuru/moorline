// Package view writes the code map as one self-contained HTML page.
package view

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/notes"
	"github.com/subbumachunuru/moorline/internal/work"
)

//go:embed page.html
var page string

const maxFiles = 400

type fileNode struct {
	Path    string `json:"path"`
	Group   string `json:"group"`
	Lines   int    `json:"lines"`
	Syms    int    `json:"syms"`
	Users   int    `json:"users"`
	Deps    int    `json:"deps"`
	Commits int    `json:"commits"`
	Rank    int    `json:"rank"`
	Notes   int    `json:"notes"`
	Stale   bool   `json:"stale"`
}

type noteInfo struct {
	Title string   `json:"title"`
	Type  string   `json:"type"`
	State string   `json:"state"`
	OK    bool     `json:"ok"`
	Body  string   `json:"body"`
	Files []string `json:"files"`
}

// Page renders the project.
func Page(p *work.Project) (string, error) {
	ix := p.Ix
	var order []int
	for i, f := range ix.Files {
		if f.Lang != "text" {
			order = append(order, i)
		}
	}
	links := func(i int) int { return len(ix.Users[i])*2 + len(ix.Deps[i]) }
	sort.SliceStable(order, func(a, b int) bool { return links(order[a]) > links(order[b]) })
	total := len(order)
	order = order[:min(maxFiles, total)]

	notesOut := []noteInfo{}
	noteCount, stale := map[string]int{}, map[string]bool{}
	for _, n := range p.Notes {
		st := n.State(ix)
		ni := noteInfo{Title: n.Title, Type: n.Type, State: st.String(), OK: st == notes.Fresh, Body: n.Body, Files: []string{}}
		for _, a := range n.Anchors {
			f, _, _ := strings.Cut(a.Target, "#")
			ni.Files = append(ni.Files, f)
			noteCount[f]++
			stale[f] = stale[f] || !ni.OK
		}
		notesOut = append(notesOut, ni)
	}

	at := map[int]int{}
	files := []fileNode{}
	for rank, i := range order {
		f := ix.Files[i]
		at[i] = rank
		files = append(files, fileNode{f.Path, folder(f.Path), f.Lines, len(f.Symbols), len(ix.Users[i]), len(ix.Deps[i]),
			ix.Hist.Commits[f.Path], rank, noteCount[f.Path], stale[f.Path]})
	}
	edges := [][2]int{}
	for _, i := range order {
		for j := range ix.Deps[i] {
			if t, ok := at[j]; ok {
				edges = append(edges, [2]int{at[i], t})
			}
		}
	}
	sort.Slice(edges, func(a, b int) bool {
		return edges[a][0] < edges[b][0] || edges[a][0] == edges[b][0] && edges[a][1] < edges[b][1]
	})
	// json.Marshal escapes <, > and &, so file names and notes cannot end
	// the script element.
	data, err := json.Marshal(map[string]any{
		"name": filepath.Base(p.Repo.Root), "total": total, "symbols": len(ix.Syms),
		"files": files, "edges": edges, "notes": notesOut,
	})
	if err != nil {
		return "", err
	}
	return strings.Replace(page, "/*DATA*/null", string(data), 1), nil
}

func folder(p string) string {
	parts := strings.Split(p, "/")
	switch len(parts) {
	case 1:
		return "(root)"
	case 2:
		return parts[0]
	}
	return parts[0] + "/" + parts[1]
}
