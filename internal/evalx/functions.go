package evalx

import (
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/work"
)

// FuncScore says how well one command finds the functions a commit changed,
// and what that costs to read.
type FuncScore struct {
	Name   string
	Named  float64 // share of the changed functions that are at least named
	Full   float64 // share whose code is printed whole
	Files  float64 // share of the changed files that are named
	Tokens float64
}

// Budgets are the token limits that Functions tries.
type Budgets struct{ Context, Read []int }

// DefaultBudgets are what the commands use when nobody says otherwise.
var DefaultBudgets = Budgets{Context: []int{work.ContextBudget}, Read: []int{work.ReadBudget}}

// Functions asks the same questions as Run, but the answer is the functions
// that each commit changed. The last two lines are the cost of reading the
// changed files whole, and of the changed functions alone.
func Functions(r *gitx.Repo, max, skip int, bs Budgets) ([]FuncScore, int, error) {
	head := r.Head()
	if head == "" {
		return nil, 0, fmt.Errorf("this repository has no commits yet")
	}
	picked, err := pick(r, head, max, skip)
	if err != nil {
		return nil, 0, err
	}
	n := len(bs.Context) + len(bs.Read) + 2
	total := make([]FuncScore, n)
	count := 0
	parsed := index.NewParseCache()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var firstErr error
	jobs := make(chan gitx.LogEntry)
	for w := 0; w < min(4, runtime.NumCPU()); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				one, err := functions(r, c, parsed, bs)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				if err == nil && one != nil {
					count++
					for i, s := range one {
						t := &total[i]
						t.Name = s.Name
						t.Named, t.Full, t.Files, t.Tokens = t.Named+s.Named, t.Full+s.Full, t.Files+s.Files, t.Tokens+s.Tokens
					}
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
	if firstErr != nil || count == 0 {
		return nil, 0, firstErr
	}
	for i := range total {
		t, k := &total[i], float64(count)
		t.Named, t.Full, t.Files, t.Tokens = t.Named/k, t.Full/k, t.Files/k, t.Tokens/k
	}
	return total, count, nil
}

func functions(r *gitx.Repo, c gitx.LogEntry, parsed *index.ParseCache, bs Budgets) ([]FuncScore, error) {
	p, err := work.OpenCommit(r.Root, c.Parent, parsed)
	if err != nil {
		return nil, err
	}
	p.Forget() // notes are from today, and could give the answer away
	d, err := work.Between(r, c.Parent, c.Hash, code)
	if err != nil {
		return nil, err
	}
	ix := p.Ix
	want, files := map[int]bool{}, map[int]bool{}
	for _, x := range d.Symbols {
		fi, ok := ix.ByPath[x.Path]
		if !ok {
			continue
		}
		for _, id := range ix.SymbolsOf(fi) {
			if s := ix.Syms[id]; s.Qual() == x.Sym && (s.Kind == "func" || s.Kind == "method") {
				want[id], files[fi] = true, true
			}
		}
	}
	if len(want) == 0 || len(want) > 15 {
		return nil, nil // nothing that existed changed, or too much to be one topic
	}
	share := func(lists ...[]int) float64 {
		got := map[int]bool{}
		for _, l := range lists {
			for _, id := range l {
				if want[id] {
					got[id] = true
				}
			}
		}
		return float64(len(got)) / float64(len(want))
	}
	inFiles := func(text string) float64 {
		n := 0
		for f := range files {
			if strings.Contains(text, ix.Files[f].Path) {
				n++
			}
		}
		return float64(n) / float64(len(files))
	}
	var out []FuncScore
	for _, b := range bs.Context {
		x := p.Context(c.Subject, b, nil)
		out = append(out, FuncScore{fmt.Sprintf("moor context (%d)", b), share(x.Syms), 0, inFiles(x.Text), float64(work.Tokens(x.Text))})
	}
	for _, b := range bs.Read {
		x := p.Read(c.Subject, b, nil)
		out = append(out, FuncScore{fmt.Sprintf("moor read (%d)", b), share(x.Full, x.Part, x.Syms), share(x.Full), inFiles(x.Text), float64(work.Tokens(x.Text))})
	}
	whole, only := 0, 0
	for f := range files {
		src, err := p.File(ix.Files[f].Path)
		if err != nil {
			return nil, err
		}
		whole += work.Tokens(string(src))
		lines := strings.Split(string(src), "\n")
		for _, id := range ix.SymbolsOf(f) {
			if s := ix.Syms[id]; want[id] && s.Line >= 1 && s.Line <= len(lines) {
				only += work.Tokens(strings.Join(lines[s.Line-1:min(max(s.End, s.Line), len(lines))], "\n"))
			}
		}
	}
	return append(out, FuncScore{"the right files, whole", 1, 1, 1, float64(whole)}, FuncScore{"only the right functions", 1, 1, 1, float64(only)}), nil
}
