// Package work answers the questions an agent has while changing code: where
// to look, what a change reaches, whether it is complete, and who else is
// changing the same thing.
package work

import (
	"fmt"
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
	Notes    []*notes.Note // in use: decisions, rules, gotchas, concepts and lessons
	NoteErrs []error
	// Dismissed are review findings that were checked and found wrong.
	Dismissed []*notes.Note
	early     []*notes.Note          // dismissals that the change under review adds
	claims    map[string]bool        // ids of all notes that it adds
	Areas     map[string]*notes.Note // folder -> its summary
	Drafts    []*notes.Note          // not used for anything until approved
	// Commit is what is being looked at, or "" for the working tree.
	Commit string
}

// OpenCommit loads a commit, such as the head of a pull request, without
// checking it out. Notes and rules come from the working tree, so that a
// pull request cannot switch off the rules it is checked against.
func OpenCommit(dir, commit string, pc *index.ParseCache) (*Project, error) {
	return load(dir, commit, func(r *gitx.Repo) (*index.Index, error) { return index.At(r, commit, pc) })
}

// load opens the repository that contains dir, indexes the version to look
// at, and reads the notes from the working tree.
func load(dir, commit string, ix func(*gitx.Repo) (*index.Index, error)) (*Project, error) {
	r, err := gitx.Open(dir)
	if err != nil {
		return nil, err
	}
	x, err := ix(r)
	if err != nil {
		return nil, err
	}
	p := &Project{Repo: r, Ix: x, Commit: commit}
	p.setNotes(notes.Load(r.Root))
	return p, nil
}

func (p *Project) setNotes(all []*notes.Note, errs []error) {
	p.Notes, p.Dismissed, p.Drafts, p.Areas, p.NoteErrs = nil, nil, nil, map[string]*notes.Note{}, errs
	for _, n := range all {
		switch {
		case n.Draft:
			p.Drafts = append(p.Drafts, n)
		case n.Type == notes.Dismissed:
			p.Dismissed = append(p.Dismissed, n)
		case n.Type == notes.Area:
			p.Areas[strings.TrimSuffix(n.Anchors[0].Target, "/")] = n
		default:
			p.Notes = append(p.Notes, n)
		}
	}
}

// Forget drops everything somebody wrote about the project.
func (p *Project) Forget() { p.setNotes(nil, nil) }

// AllNotes lists every note, whatever its role.
func (p *Project) AllNotes() []*notes.Note {
	all := append(append(append([]*notes.Note(nil), p.Notes...), p.Dismissed...), p.Drafts...)
	for _, n := range p.Areas {
		all = append(all, n)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	return all
}

// File returns a file as it is in the version being looked at.
func (p *Project) File(file string) ([]byte, error) {
	if p.Commit == "" {
		return p.Repo.Read(file)
	}
	name := p.Commit + ":" + file
	m, err := p.Repo.Blobs([]string{name})
	if err == nil && m[name] == nil {
		err = fmt.Errorf("%s is not in %.9s", file, p.Commit)
	}
	return m[name], err
}

// Open loads the project that contains dir.
func Open(dir string) (*Project, error) { return load(dir, "", index.Load) }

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
	// Old and New hold the contents of changed code files. A missing entry
	// means the file was added or removed.
	Old, New map[string][]byte
	// Was holds the parsed old versions.
	Was map[string]*lang.File
	// Moved leads from a new file to the removed one it continues.
	Moved map[string]string
}

// Between compares a commit with another, or with r's working tree when to
// is "".
func Between(r *gitx.Repo, from, to string, keep func(string) bool) (*Delta, error) {
	files, err := r.Changed(from, to)
	if err != nil {
		return nil, err
	}
	d := &Delta{Old: map[string][]byte{}, New: map[string][]byte{}, Was: map[string]*lang.File{}, Moved: map[string]string{}}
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
	now := map[string]*lang.File{}
	for _, f := range d.Files {
		if l := lang.Detect(f); l == "" || l == "text" {
			continue
		}
		var old, cur *lang.File
		if b, ok := blobs[from+":"+f]; ok {
			old = lang.Parse(f, b)
			d.Old[f], d.Was[f] = b, old
		}
		if to != "" {
			if b, ok := blobs[to+":"+f]; ok {
				cur = lang.Parse(f, b)
				d.New[f] = b
			}
		} else if b, err := r.Read(f); err == nil {
			cur = lang.Parse(f, b)
			d.New[f] = b
		}
		now[f] = cur
	}
	d.Moved = moves(d.Files, d.Was, now)
	for _, f := range d.Files {
		old := d.Was[f]
		if from, ok := d.Moved[f]; ok {
			old = d.Was[from]
		}
		d.Symbols = append(d.Symbols, Diff(f, old, now[f])...)
	}
	return d, nil
}

// moves pairs added files with removed ones that define mostly the same
// things, so that a move does not look like all new code.
func moves(files []string, was, now map[string]*lang.File) map[string]string {
	out := map[string]string{}
	taken := map[string]bool{}
	for _, f := range files {
		cur := now[f]
		if cur == nil || was[f] != nil {
			continue
		}
		have := groups(cur)
		best, from := 0.0, ""
		for _, g := range files {
			old := was[g]
			if old == nil || now[g] != nil || taken[g] || old.Lang != cur.Lang {
				continue
			}
			before, same := groups(old), 0.0
			for q := range before {
				if have[q] != nil {
					same++
				}
			}
			score := same / float64(max(1, len(have), len(before)))
			if old.Hash == cur.Hash {
				score = 1
			}
			if score > best {
				best, from = score, g
			}
		}
		if best >= 0.5 {
			out[f], taken[from] = from, true
		}
	}
	return out
}

// only narrows a change to one file. The contents of the others stay, to
// tell code that moved from code that is gone.
func (d *Delta) only(f string) *Delta {
	one := *d
	one.Files, one.Symbols = nil, nil
	for _, x := range d.Files {
		if x == f {
			one.Files = []string{f}
		}
	}
	for _, c := range d.Symbols {
		if c.Path == f {
			one.Symbols = append(one.Symbols, c)
		}
	}
	return &one
}

// Base is where this branch's work starts: the merge base with the default
// branch. rev, when given, replaces the default branch.
func Base(r *gitx.Repo, rev string) (string, error) { return BaseOf(r, rev, "HEAD") }

// BaseOf is Base for any commit.
func BaseOf(r *gitx.Repo, rev, head string) (string, error) {
	if rev == "" {
		if rev = r.DefaultBranch(); rev == "" {
			rev = head
		}
	}
	c, err := r.Commit(rev)
	if err != nil {
		return "", err
	}
	if mb, err := r.MergeBase(c, head); err == nil && mb != "" {
		return mb, nil
	}
	return c, nil
}
