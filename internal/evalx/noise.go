package evalx

import (
	"fmt"
	"runtime"
	"sort"
	"sync"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/work"
)

// Noise is how often each check speaks up on commits that were accepted.
// Most of what it says about those is a false alarm, so lower is better.
type Noise struct {
	Commits int
	Quiet   int // commits with no error and no warning
	Kinds   []NoiseKind
}

// NoiseKind counts one kind of finding.
type NoiseKind struct {
	Name             string
	Level            string
	Commits, Reports int
	Samples          []string
}

// Checks runs every check on up to max recent commits that changed code.
func Checks(r *gitx.Repo, max, skip int) (*Noise, error) {
	head := r.Head()
	if head == "" {
		return nil, fmt.Errorf("this repository has no commits yet")
	}
	log, err := r.Log(head, (max+skip)*6)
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
		if c.Parent != "" && n > 0 && len(c.Files) <= 40 {
			picked = append(picked, c)
		}
	}
	picked = picked[min(skip, len(picked)):]
	picked = picked[:min(max, len(picked))]
	cache := index.NewParseCache()
	res := &Noise{Commits: len(picked)}
	all := make([][]work.Finding, len(picked))
	errs := make([]error, len(picked))
	var wg sync.WaitGroup
	slots := make(chan struct{}, max1(runtime.NumCPU()/2))
	for i, c := range picked {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			p, err := work.OpenCommit(r.Root, c.Hash, cache)
			if err == nil {
				all[i], err = p.Check(c.Parent, "")
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	kinds := map[string]*NoiseKind{}
	for i, fs := range all {
		if errs[i] != nil {
			return nil, fmt.Errorf("%.9s: %w", picked[i].Hash, errs[i])
		}
		loud := false
		in := map[string]bool{}
		for _, f := range fs {
			loud = loud || f.Level != "info"
			k := kinds[f.Kind]
			if k == nil {
				k = &NoiseKind{Name: f.Kind, Level: f.Level}
				kinds[f.Kind] = k
			}
			k.Reports++
			if !in[f.Kind] {
				in[f.Kind] = true
				k.Commits++
			}
			k.Samples = append(k.Samples, fmt.Sprintf("%.9s %s", picked[i].Hash, f))
		}
		if !loud {
			res.Quiet++
		}
	}
	for _, k := range kinds {
		res.Kinds = append(res.Kinds, *k)
	}
	sort.Slice(res.Kinds, func(a, b int) bool {
		x, y := res.Kinds[a], res.Kinds[b]
		return x.Commits > y.Commits || x.Commits == y.Commits && x.Name < y.Name
	})
	return res, nil
}

func max1(n int) int { return max(1, n) }
