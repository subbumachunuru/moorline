package work

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Peer is another line of work that touches the same code as this one.
type Peer struct {
	Name  string   `json:"name"`
	Links []string `json:"links"`
	worst int
}

const maxBranches = 40

// Peers compares this branch with every other unmerged branch and worktree,
// symbol by symbol. Nobody has to announce what they are doing: the diffs
// already say it.
func (p *Project) Peers() ([]Peer, error) {
	start, err := Base(p.Repo, "")
	if err != nil {
		return nil, err
	}
	mine, err := Between(p.Repo, start, "", nil)
	if err != nil {
		return nil, err
	}
	if len(mine.Files) == 0 {
		return nil, nil
	}
	var out []Peer
	err = p.others(func(name string, theirs *Delta) {
		if pr := p.compare(mine, theirs); len(pr.Links) > 0 {
			pr.Name = name
			out = append(out, pr)
		}
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].worst > out[j].worst })
	return out, err
}

// Busy lists other branches and worktrees that change any of these files.
func (p *Project) Busy(files []int) ([]string, error) {
	want := map[string]bool{}
	for _, f := range files {
		want[p.Ix.Files[f].Path] = true
	}
	var out []string
	err := p.others(func(name string, theirs *Delta) {
		var hit []string
		for _, f := range theirs.Files {
			if want[f] {
				hit = append(hit, f)
			}
		}
		if len(hit) > 0 {
			out = append(out, name+": "+some(hit, 3))
		}
	})
	return out, err
}

// others visits every other worktree and unmerged branch.
func (p *Project) others(visit func(name string, theirs *Delta)) error {
	r := p.Repo
	base := r.DefaultBranch()
	if base == "" {
		return fmt.Errorf("no main or master branch to compare with")
	}
	baseCommit, err := r.Commit(base)
	if err != nil {
		return err
	}
	head, me := r.Head(), r.Branch()
	done := map[string]bool{me: true, "origin/" + me: true, base: true, strings.TrimPrefix(base, "origin/"): true}
	for _, w := range r.Worktrees() {
		if same(w.Path, r.Root) {
			continue
		}
		o, err := gitx.Open(w.Path)
		if err != nil {
			continue // the folder is gone
		}
		from, err := Base(o, baseCommit)
		if err != nil {
			continue
		}
		theirs, err := Between(o, from, "", nil)
		if err != nil {
			continue
		}
		name := "worktree " + filepath.Base(w.Path)
		if w.Branch != "" {
			name += " (" + w.Branch + ")"
			done[w.Branch] = true
		}
		visit(name, theirs)
	}
	seen := map[string]bool{head: true}
	for _, b := range r.Branches(maxBranches) {
		c, err := r.Commit(b)
		if err != nil || seen[c] || done[b] {
			continue
		}
		seen[c] = true
		mb, err := r.MergeBase(baseCommit, c)
		if err != nil || mb == c {
			continue // unrelated history, or already merged
		}
		if x, err := r.MergeBase(head, c); err == nil && x == c {
			continue // this branch already contains it
		}
		theirs, err := Between(r, mb, c, nil)
		if err != nil {
			continue
		}
		visit("branch "+b, theirs)
	}
	return nil
}

func same(a, b string) bool {
	x, err1 := filepath.EvalSymlinks(a)
	y, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && x == y
}

func (p *Project) compare(mine, theirs *Delta) Peer {
	var pr Peer
	add := func(weight int, format string, a ...any) {
		pr.worst = max(pr.worst, weight)
		pr.Links = append(pr.Links, fmt.Sprintf(format, a...))
	}
	their := map[string]Change{}
	for _, c := range theirs.Symbols {
		their[c.ID()] = c
	}
	clashed := map[string]bool{}
	for _, c := range mine.Symbols {
		o, ok := their[c.ID()]
		if !ok || (o.Kind == c.Kind && o.New == c.New) {
			continue
		}
		clashed[c.Path] = true
		add(3, "SAME CODE: both change %s (you: %s, they: %s)", c.ID(), c.Kind, o.Kind)
	}
	p.contracts(mine, theirs, func(c Change, user string) {
		add(2, "THEY CHANGE WHAT YOU USE: %s (%s), used by your %s", c.ID(), c.Kind, user)
	})
	p.contracts(theirs, mine, func(c Change, user string) {
		add(2, "YOU CHANGE WHAT THEY USE: %s (%s), used by their %s", c.ID(), c.Kind, user)
	})
	for _, c := range mine.Symbols {
		if c.Kind != Added || lang.IsTest(c.Path) || len(c.Sym) < 6 {
			continue
		}
		for _, o := range theirs.Symbols {
			if o.Kind == Added && o.Sym == c.Sym && o.Path != c.Path && !lang.IsTest(o.Path) {
				add(1, "MAYBE THE SAME JOB: both add %s (you: %s, they: %s)", c.Sym, c.Path, o.Path)
			}
		}
	}
	files := map[string]bool{}
	for _, f := range theirs.Files {
		files[f] = true
	}
	for _, f := range mine.Files {
		if files[f] && !clashed[f] {
			add(0, "same file, different parts: %s", f)
		}
	}
	return pr
}

// contracts calls report for each symbol whose contract one side changes and
// that code changed by user relies on.
func (p *Project) contracts(user, changer *Delta, report func(c Change, by string)) {
	for _, c := range changer.Symbols {
		if c.Kind != Signature && c.Kind != Removed {
			continue
		}
		name := c.Sym[strings.LastIndexByte(c.Sym, '.')+1:]
		if len(name) < 4 || len(p.Ix.Named(name)) > 1 {
			continue // too common to be sure which one is meant
		}
		for _, u := range user.Symbols {
			if u.ID() != c.ID() && lang.Detect(u.Path) == lang.Detect(c.Path) && usesName(u.Refs, name, c) {
				report(c, u.ID())
				break
			}
		}
	}
}
