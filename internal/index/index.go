// Package index builds the code graph: files, symbols, who uses what, which
// files change together, and the words people use for each file.
package index

import (
	"encoding/gob"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Sym points at one symbol of one file.
type Sym struct {
	File int
	*lang.Symbol
}

// Edge says one symbol uses another. Sure is false when the link was guessed
// from a method name alone.
type Edge struct {
	To   int
	Sure bool
}

// Index is the whole graph for one state of the repository.
type Index struct {
	Files  []*lang.File
	ByPath map[string]int
	Syms   []Sym
	byName map[string][]int
	bySym  [][]int // file -> its symbols
	// Out and In are symbol edges. FileIn holds uses from code outside any
	// symbol, such as top-level statements: symbol -> files.
	Out, In [][]Edge
	FileIn  map[int][]int
	// Deps and Users are file-level edges from imports and symbol uses.
	Deps, Users []map[int]float64
	Hist        *History
	search      *searcher
}

type cached struct {
	Size, MTime int64
	File        *lang.File
}

type cacheFile struct {
	Version string
	Files   map[string]cached
}

// Version is mixed into the cache key, so a new build never reads symbols
// parsed by an old one. It is set by main.
var Version = "dev"

// Load indexes the working tree, reusing the cache for unchanged files.
func Load(r *gitx.Repo) (*Index, error) {
	paths, err := r.Files()
	if err != nil {
		return nil, err
	}
	cachePath := filepath.Join(r.StateDir(), "index.gob")
	old := cacheFile{}
	if f, err := os.Open(cachePath); err == nil {
		if gob.NewDecoder(f).Decode(&old) != nil || old.Version != Version {
			old = cacheFile{}
		}
		f.Close()
	}
	next := cacheFile{Version: Version, Files: map[string]cached{}}
	var files []*lang.File
	var mu sync.Mutex
	var wg sync.WaitGroup
	work := make(chan string)
	dirty := false
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range work {
				st, err := os.Lstat(filepath.Join(r.Root, filepath.FromSlash(p)))
				if err != nil || !st.Mode().IsRegular() {
					continue
				}
				c, ok := old.Files[p]
				fresh := ok && c.Size == st.Size() && c.MTime == st.ModTime().UnixNano()
				if !fresh {
					b, err := r.Read(p)
					if err != nil || isBinary(b) {
						continue
					}
					c = cached{st.Size(), st.ModTime().UnixNano(), lang.Parse(p, b)}
				}
				mu.Lock()
				dirty = dirty || !fresh
				next.Files[p] = c
				files = append(files, c.File)
				mu.Unlock()
			}
		}()
	}
	for _, p := range paths {
		if lang.Detect(p) != "" {
			work <- p
		}
	}
	close(work)
	wg.Wait()
	if dirty || len(next.Files) != len(old.Files) {
		saveGob(cachePath, next) // a lost cache only costs time
	}
	return Build(files, loadHistory(r), ModuleMap(files, r.Read)), nil
}

func isBinary(b []byte) bool {
	for i := 0; i < len(b) && i < 8000; i++ {
		if b[i] == 0 {
			return true
		}
	}
	return false
}

func saveGob(p string, v any) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := gob.NewEncoder(tmp).Encode(v); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// ModuleMap finds the Go modules in a tree: directory -> module path.
func ModuleMap(files []*lang.File, read func(string) ([]byte, error)) map[string]string {
	mods := map[string]string{}
	for _, f := range files {
		if path.Base(f.Path) != "go.mod" {
			continue
		}
		b, err := read(f.Path)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if m, ok := strings.CutPrefix(strings.TrimSpace(l), "module "); ok {
				mods[path.Dir(f.Path)] = strings.Trim(strings.TrimSpace(m), `"`)
				break
			}
		}
	}
	return mods
}

// Build links parsed files into a graph.
func Build(files []*lang.File, hist *History, mods map[string]string) *Index {
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	ix := &Index{Files: files, ByPath: map[string]int{}, byName: map[string][]int{},
		bySym: make([][]int, len(files)), FileIn: map[int][]int{}, Hist: hist}
	for i, f := range files {
		ix.ByPath[f.Path] = i
		for k := range f.Symbols {
			id := len(ix.Syms)
			s := &f.Symbols[k]
			ix.Syms = append(ix.Syms, Sym{i, s})
			ix.byName[s.Name] = append(ix.byName[s.Name], id)
			ix.bySym[i] = append(ix.bySym[i], id)
		}
	}
	ix.link(mods)
	return ix
}

// SymbolsOf lists the symbols of a file in source order.
func (ix *Index) SymbolsOf(file int) []int { return ix.bySym[file] }

// Path is the file path a symbol lives in.
func (ix *Index) Path(sym int) string { return ix.Files[ix.Syms[sym].File].Path }

// ID is a symbol's address: path#Owner.Name.
func (ix *Index) ID(sym int) string { return ix.Path(sym) + "#" + ix.Syms[sym].Qual() }

// Named returns symbols with exactly this name.
func (ix *Index) Named(name string) []int { return ix.byName[name] }

func (ix *Index) link(mods map[string]string) {
	n := len(ix.Files)
	ix.Out, ix.In = make([][]Edge, len(ix.Syms)), make([][]Edge, len(ix.Syms))
	ix.Deps, ix.Users = make([]map[int]float64, n), make([]map[int]float64, n)
	for i := range ix.Deps {
		ix.Deps[i], ix.Users[i] = map[int]float64{}, map[int]float64{}
	}
	res := newResolver(ix, mods)
	for fi, f := range ix.Files {
		sc := res.scope(fi)
		if f.Lang != "go" { // a Go import names a folder, so only uses say which file
			for t := range sc.imported {
				ix.addDep(fi, t, 0.5)
			}
		}
		for _, id := range ix.bySym[fi] {
			seen := map[int]bool{id: true}
			for _, ref := range ix.Syms[id].Refs {
				for _, e := range res.resolve(sc, id, ref) {
					if seen[e.To] {
						continue
					}
					seen[e.To] = true
					ix.Out[id] = append(ix.Out[id], e)
					ix.In[e.To] = append(ix.In[e.To], Edge{id, e.Sure})
					ix.addDep(fi, ix.Syms[e.To].File, weight(e))
				}
			}
		}
		for _, ref := range f.Refs {
			for _, e := range res.resolve(sc, -1, ref) {
				ix.FileIn[e.To] = append(ix.FileIn[e.To], fi)
				ix.addDep(fi, ix.Syms[e.To].File, weight(e))
			}
		}
	}
}

func weight(e Edge) float64 {
	if e.Sure {
		return 1
	}
	return 0.3
}

func (ix *Index) addDep(from, to int, w float64) {
	if from == to {
		return
	}
	ix.Deps[from][to] += w
	ix.Users[to][from] += w
}
