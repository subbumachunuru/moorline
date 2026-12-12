// Package work answers the questions an agent has while changing code: where
// to look, what a change reaches, whether it is complete, and who else is
// changing the same thing.
package work

import (
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// Project is everything the commands need, loaded once.
type Project struct {
	Repo     *gitx.Repo
	Ix       *index.Index
	Notes    []*notes.Note
	NoteErrs []error
}

// Open loads the project that contains dir.
func Open(dir string) (*Project, error) {
	r, err := gitx.Open(dir)
	if err != nil {
		return nil, err
	}
	ix, err := index.Load(r)
	if err != nil {
		return nil, err
	}
	p := &Project{Repo: r, Ix: ix}
	p.Notes, p.NoteErrs = notes.Load(r.Root)
	return p, nil
}

// Kind of change to a symbol.
type Kind string

const (
	Added     Kind = "added"
	Removed   Kind = "removed"
	Signature Kind = "signature changed"
	Body      Kind = "body changed"
)

// Change is one symbol that differs between two versions.
type Change struct {
	Path string
	Sym  string
	Kind Kind
	New  string // body hash after the change
	Refs []lang.Ref
}

// ID is the symbol's address.
func (c Change) ID() string { return c.Path + "#" + c.Sym }

type group struct {
	sig, body string
	refs      []lang.Ref
}

func groups(f *lang.File) map[string]*group {
	m := map[string]*group{}
	if f == nil {
		return m
	}
	for i := range f.Symbols {
		s := &f.Symbols[i]
		g := m[s.Qual()]
		if g == nil {
			g = &group{}
			m[s.Qual()] = g
		}
		g.sig += s.SigHash
		g.body += s.BodyHash
		g.refs = append(g.refs, s.Refs...)
	}
	return m
}

// Diff compares two versions of a file. Either may be nil.
func Diff(path string, old, cur *lang.File) []Change {
	a, b := groups(old), groups(cur)
	var out []Change
	for q, g := range b {
		c := Change{Path: path, Sym: q, New: g.body, Refs: g.refs}
		o := a[q]
		switch {
		case o == nil:
			c.Kind = Added
		case o.sig != g.sig:
			c.Kind = Signature
		case o.body != g.body:
			c.Kind = Body
		default:
			continue
		}
		out = append(out, c)
	}
	for q := range a {
		if b[q] == nil {
			out = append(out, Change{Path: path, Sym: q, Kind: Removed})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sym < out[j].Sym })
	return out
}

// Delta is a set of changed files and the symbols that changed in them.
type Delta struct {
	Files   []string
	Symbols []Change
}

// Between compares a commit with another, or with r's working tree when to
// is "".
func Between(r *gitx.Repo, from, to string, keep func(string) bool) (*Delta, error) {
	files, err := r.Changed(from, to)
	if err != nil {
		return nil, err
	}
	d := &Delta{}
	var names []string
	for _, f := range files {
		if strings.HasPrefix(f, ".moor/") || (keep != nil && !keep(f)) {
			continue
		}
		d.Files = append(d.Files, f)
		if l := lang.Detect(f); l == "" || l == "text" {
			continue
		}
		names = append(names, from+":"+f)
		if to != "" {
			names = append(names, to+":"+f)
		}
	}
	blobs, err := r.Blobs(names)
	if err != nil {
		return nil, err
	}
	for _, f := range d.Files {
		if l := lang.Detect(f); l == "" || l == "text" {
			continue
		}
		var old, cur *lang.File
		if b, ok := blobs[from+":"+f]; ok {
			old = lang.Parse(f, b)
		}
		if to != "" {
			if b, ok := blobs[to+":"+f]; ok {
				cur = lang.Parse(f, b)
			}
		} else if b, err := r.Read(f); err == nil {
			cur = lang.Parse(f, b)
		}
		d.Symbols = append(d.Symbols, Diff(f, old, cur)...)
	}
	return d, nil
}

// Base is where this branch's work starts: the merge base with the default
// branch. rev, when given, replaces the default branch.
func Base(r *gitx.Repo, rev string) (string, error) {
	if rev == "" {
		if rev = r.DefaultBranch(); rev == "" {
			rev = "HEAD"
		}
	}
	c, err := r.Commit(rev)
	if err != nil {
		return "", err
	}
	if mb, err := r.MergeBase(c, "HEAD"); err == nil && mb != "" {
		return mb, nil
	}
	return c, nil
}
