// Package evalx measures how well moorline finds the right files, using the
// repository's own history as the answer key.
//
// For each past commit, the question is its message and the answer is the
// code it changed. The index is rebuilt from the commit's parent, and history
// is read from the parent too, so nothing from the answer can leak in.
package evalx

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Score holds one method's averages.
type Score struct {
	Name                  string
	Recall5, Recall10     float64
	AnyIn5, MRR           float64
	Misses                int
	recall5s, recall10s   float64
	anys, reciprocalRanks float64
}

// Result is one evaluation.
type Result struct {
	Commits, Files int
	Scores         []Score
	Worst          []string // commits where nothing right was in the top ten
}

type method struct {
	name string
	rank func(ix *index.Index, q string) []int
}

var methods = []method{
	{"keyword count (like grep)", keywordCount},
	{"weighted text", ranker(index.TextOnly)},
	{"+ commit history", ranker(index.WithHistory)},
	{"+ code graph (moor context)", ranker(index.Full)},
}

func ranker(m index.Mode) func(*index.Index, string) []int {
	return func(ix *index.Index, q string) []int {
		var out []int
		for _, h := range ix.Search(q, m, 60) {
			out = append(out, h.File)
		}
		return out
	}
}

// keywordCount ranks by how many of the words a file contains, then by how
// often: roughly what searching for each word by hand gives.
func keywordCount(ix *index.Index, q string) []int {
	type s struct{ i, distinct, total int }
	var ss []s
	words := map[string]bool{}
	for _, w := range lang.Words(q) {
		words[w] = true
	}
	for i, f := range ix.Files {
		x := s{i: i}
		for w := range words {
			if n := f.Text[w]; n > 0 {
				x.distinct++
				x.total += n
			}
		}
		if x.distinct > 0 {
			ss = append(ss, x)
		}
	}
	sort.SliceStable(ss, func(a, b int) bool {
		if ss[a].distinct != ss[b].distinct {
			return ss[a].distinct > ss[b].distinct
		}
		return ss[a].total > ss[b].total
	})
	var out []int
	for _, x := range ss {
		out = append(out, x.i)
	}
	return out
}

var chores = []string{"bump", "release", "revert", "merge", "chore", "version", "update dep", "build(deps", "gofmt", "lint", "format"}

func usable(c gitx.LogEntry) bool {
	low := strings.ToLower(c.Subject)
	for _, p := range chores {
		if strings.HasPrefix(low, p) {
			return false
		}
	}
	return c.Parent != "" && len(lang.Words(c.Subject)) >= 3 && len(c.Files) <= 20
}

func code(p string) bool {
	l := lang.Detect(p)
	return l != "" && l != "text" && !lang.IsTest(p)
}

// Run evaluates up to max recent commits, after skipping the newest skip.
func Run(r *gitx.Repo, max, skip int) (*Result, error) {
	head := r.Head()
	if head == "" {
		return nil, fmt.Errorf("this repository has no commits yet")
	}
	log, err := r.Log(head, (max+skip)*8)
	if err != nil {
		return nil, err
	}
	var picked []gitx.LogEntry
	for _, c := range log {
		n := 0
		for _, f := range c.Files {
			if code(f) {
				n++
			}
		}
		if !usable(c) || n == 0 || n > 8 {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if picked = append(picked, c); len(picked) == max {
			break
		}
	}
	res := &Result{Scores: make([]Score, len(methods))}
	for i, m := range methods {
		res.Scores[i].Name = m.name
	}
	parsed := &parseCache{files: map[string]*lang.File{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var firstErr error
	jobs := make(chan gitx.LogEntry)
	for w := 0; w < min(4, runtime.NumCPU()); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				ranks, truth, nFiles, err := one(r, c, parsed)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				if err == nil && truth > 0 {
					res.add(c, ranks, truth, nFiles)
				}
				mu.Unlock()
			}
		}()
	}
	for _, c := range picked {
		jobs <- c
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if res.Commits == 0 {
		return nil, fmt.Errorf("no commits here can be used: moor eval needs commits with a descriptive message that change existing code")
	}
	n := float64(res.Commits)
	for i := range res.Scores {
		s := &res.Scores[i]
		s.Recall5, s.Recall10, s.AnyIn5, s.MRR = s.recall5s/n, s.recall10s/n, s.anys/n, s.reciprocalRanks/n
	}
	sort.Strings(res.Worst)
	return res, nil
}

func (res *Result) add(c gitx.LogEntry, ranks [][]int, truth, nFiles int) {
	res.Commits++
	res.Files = max(res.Files, nFiles)
	for i, rs := range ranks {
		s := &res.Scores[i]
		in5, in10, first := 0, 0, 0
		for _, r := range rs {
			if r <= 5 {
				in5++
			}
			if r <= 10 {
				in10++
			}
			if first == 0 || r < first {
				first = r
			}
		}
		// With more than five right answers, five is all a top five can hold.
		s.recall5s += float64(in5) / float64(min(truth, 5))
		s.recall10s += float64(in10) / float64(min(truth, 10))
		if in5 > 0 {
			s.anys++
		}
		if first > 0 {
			s.reciprocalRanks += 1 / float64(first)
		}
		if in10 == 0 {
			s.Misses++
			if i == len(ranks)-1 {
				res.Worst = append(res.Worst, c.Hash[:9]+" "+c.Subject)
			}
		}
	}
}

// one returns, per method, the 1-based ranks of the right files.
func one(r *gitx.Repo, c gitx.LogEntry, parsed *parseCache) ([][]int, int, int, error) {
	ix, err := at(r, c.Parent, parsed)
	if err != nil {
		return nil, 0, 0, err
	}
	want := map[int]bool{}
	for _, f := range c.Files {
		if i, ok := ix.ByPath[f]; ok && code(f) {
			want[i] = true
		}
	}
	var out [][]int
	for _, m := range methods {
		var ranks []int
		pos := 0
		for _, f := range m.rank(ix, c.Subject) {
			if !code(ix.Files[f].Path) {
				continue // the answer key holds only code, so rank only code
			}
			pos++
			if want[f] {
				ranks = append(ranks, pos)
			}
		}
		out = append(out, ranks)
	}
	return out, len(want), len(ix.Files), nil
}

type parseCache struct {
	mu    sync.Mutex
	files map[string]*lang.File
}

// at builds the index of a past commit straight from git objects.
func at(r *gitx.Repo, commit string, pc *parseCache) (*index.Index, error) {
	tree, err := r.Tree(commit)
	if err != nil {
		return nil, err
	}
	var files []*lang.File
	var need []gitx.Entry
	var ids []string
	pc.mu.Lock()
	for _, e := range tree {
		if lang.Detect(e.Path) == "" {
			continue
		}
		if f, ok := pc.files[e.Blob+e.Path]; ok {
			if f != nil {
				files = append(files, f)
			}
			continue
		}
		need, ids = append(need, e), append(ids, e.Blob)
	}
	pc.mu.Unlock()
	blobs, err := r.Blobs(ids)
	if err != nil {
		return nil, err
	}
	for _, e := range need {
		var f *lang.File
		if b, ok := blobs[e.Blob]; ok && len(b) <= 512<<10 {
			f = lang.Parse(e.Path, b)
			files = append(files, f)
		}
		pc.mu.Lock()
		pc.files[e.Blob+e.Path] = f
		pc.mu.Unlock()
	}
	log, err := r.Log(commit, index.HistoryDepth)
	if err != nil {
		return nil, err
	}
	return index.Build(files, index.NewHistory(log), index.ModuleMap(files, func(p string) ([]byte, error) {
		m, err := r.Blobs([]string{commit + ":" + p})
		return m[commit+":"+p], err
	})), nil
}
