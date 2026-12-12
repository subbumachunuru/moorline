package index

import (
	"encoding/gob"
	"os"
	"path/filepath"
	"sort"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// History is what git log teaches: which files change together, and which
// words commit messages use for each file.
type History struct {
	Head    string
	Version string
	Commits map[string]int            // file -> commits that touched it
	Pairs   map[string]map[string]int // file -> other file -> shared commits
	Words   map[string]map[string]float64
}

const (
	// HistoryDepth is how many commits are read.
	HistoryDepth = 1500
	bigCommit    = 25 // commits touching more files say little about any one
)

// NewHistory digests a log.
func NewHistory(log []gitx.LogEntry) *History {
	h := &History{Commits: map[string]int{}, Pairs: map[string]map[string]int{}, Words: map[string]map[string]float64{}}
	for _, c := range log {
		if len(c.Files) == 0 || len(c.Files) > bigCommit {
			continue
		}
		words := lang.Words(c.Subject)
		for _, f := range c.Files {
			h.Commits[f]++
			if h.Words[f] == nil {
				h.Words[f], h.Pairs[f] = map[string]float64{}, map[string]int{}
			}
			for _, w := range words {
				h.Words[f][w] += 1 / float64(len(c.Files))
			}
			for _, g := range c.Files {
				if g != f {
					h.Pairs[f][g]++
				}
			}
		}
	}
	return h
}

func loadHistory(r *gitx.Repo) *History {
	head := r.Head()
	if head == "" {
		return NewHistory(nil)
	}
	p := filepath.Join(r.StateDir(), "history.gob")
	if f, err := os.Open(p); err == nil {
		h := &History{}
		err = gob.NewDecoder(f).Decode(h)
		f.Close()
		if err == nil && h.Head == head && h.Version == Version {
			return h
		}
	}
	log, err := r.Log(head, HistoryDepth)
	if err != nil {
		return NewHistory(nil)
	}
	h := NewHistory(log)
	h.Head, h.Version = head, Version
	saveGob(p, h)
	return h
}

// Partner is a file that tends to change together with another.
type Partner struct {
	Path          string
	Shared, Total int
}

// Partners lists files that changed in at least a third of a file's commits,
// and at least three times.
func (h *History) Partners(file string) []Partner {
	var out []Partner
	total := h.Commits[file]
	for g, n := range h.Pairs[file] {
		if n >= 3 && n*3 >= total {
			out = append(out, Partner{g, n, total})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Shared != out[j].Shared {
			return out[i].Shared > out[j].Shared
		}
		return out[i].Path < out[j].Path
	})
	return out
}
