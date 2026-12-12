package index

import (
	"path"
	"strings"

	"github.com/subbumachunuru/moorline/internal/lang"
)

// resolver links names to definitions using each file's imports. It prefers
// to miss a link rather than invent one: a wrong caller costs an agent more
// than a missing one.
type resolver struct {
	ix     *Index
	byDir  map[string][]int
	suffix map[string][]int // last path part without extension -> files
	mods   map[string]string
	pkgs   map[string][]int // declared package -> files
	public map[int][]int    // file -> itself and what it re-exports
}

// scope is what one file can see.
type scope struct {
	file     int
	imported map[int]bool
	byQual   map[string][]int // import alias -> files
	byName   map[string][]int // imported name -> files
	near     []int            // files of the same package
}

func newResolver(ix *Index, mods map[string]string) *resolver {
	r := &resolver{ix: ix, byDir: map[string][]int{}, suffix: map[string][]int{}, mods: mods, pkgs: map[string][]int{}, public: map[int][]int{}}
	for i, f := range ix.Files {
		if f.Lang == "text" {
			continue
		}
		r.byDir[path.Dir(f.Path)] = append(r.byDir[path.Dir(f.Path)], i)
		stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
		r.suffix[stem] = append(r.suffix[stem], i)
		if f.Package != "" && f.Lang != "go" {
			r.pkgs[f.Package] = append(r.pkgs[f.Package], i)
		}
	}
	return r
}

func family(l string) string {
	switch l {
	case "js", "ts":
		return "js"
	case "java", "kotlin":
		return "jvm"
	}
	return l
}

// find returns files whose path, without extension, ends with parts.
func (r *resolver) find(parts []string, fam string) []int {
	if len(parts) == 0 {
		return nil
	}
	want := strings.Join(parts, "/")
	var out []int
	for _, i := range r.suffix[parts[len(parts)-1]] {
		f := r.ix.Files[i]
		p := strings.TrimSuffix(f.Path, path.Ext(f.Path))
		if family(f.Lang) == fam && (p == want || strings.HasSuffix(p, "/"+want)) {
			out = append(out, i)
		}
	}
	return out
}

// pythonRoot finds an absolute import the way Python would: from the project
// root or a source folder first, then beside the importing file. A match
// anywhere else counts only if it is the single one and not a test fixture.
func (r *resolver) pythonRoot(dir string, parts []string) []int {
	if len(parts) == 0 {
		return nil
	}
	want := strings.Join(parts, "/")
	best, bestRank, ties := -1, 4, 0
	for _, i := range append(r.find(parts, "python"), r.find(append(append([]string(nil), parts...), "__init__"), "python")...) {
		p := strings.TrimSuffix(strings.TrimSuffix(r.ix.Files[i].Path, path.Ext(r.ix.Files[i].Path)), "/__init__")
		root := strings.TrimSuffix(strings.TrimSuffix(p, want), "/")
		rank := 3
		switch {
		case root == "" || root == "src" || root == "lib" || root == "python":
			rank = 0
		case root == dir:
			rank = 1
		case strings.HasSuffix(root, "/src"):
			rank = 2
		case r.ix.Files[i].Test:
			continue
		}
		if rank < bestRank {
			best, bestRank, ties = i, rank, 1
		} else if rank == bestRank {
			ties++
		}
	}
	if ties != 1 {
		return nil
	}
	return []int{best}
}

func only(files []int) []int {
	if len(files) == 1 {
		return files
	}
	return nil
}

func (r *resolver) module(f *lang.File, im lang.Import) []int {
	dir := path.Dir(f.Path)
	exact := func(p string) []int {
		p = path.Clean(p)
		for _, c := range []string{p, p + "/index", p + "/__init__"} {
			for _, i := range r.suffix[path.Base(c)] {
				g := r.ix.Files[i]
				if family(g.Lang) == family(f.Lang) && strings.TrimSuffix(g.Path, path.Ext(g.Path)) == c {
					return []int{i}
				}
			}
		}
		return nil
	}
	switch f.Lang {
	case "go":
		best := ""
		for d, m := range r.mods {
			if im.Path == m || strings.HasPrefix(im.Path, m+"/") {
				if cand := path.Join(d, strings.TrimPrefix(im.Path, m)); best == "" || len(cand) < len(best) {
					best = cand
				}
			}
		}
		if best == "" {
			return nil
		}
		var out []int
		for _, i := range r.byDir[best] {
			if g := r.ix.Files[i]; g.Lang == "go" && !strings.HasSuffix(g.Path, "_test.go") {
				out = append(out, i)
			}
		}
		return out
	case "js", "ts":
		p := im.Path
		for _, e := range []string{".js", ".jsx", ".ts", ".tsx", ".mjs"} { // ESM imports name the output file
			p = strings.TrimSuffix(p, e)
		}
		if strings.HasPrefix(p, ".") {
			return exact(path.Join(dir, p))
		}
		for _, a := range []string{"@/", "~/", "#/", "src/"} { // common path aliases
			if rest, ok := strings.CutPrefix(p, a); ok {
				parts := strings.Split(rest, "/")
				if fs := r.find(parts, "js"); len(fs) > 0 {
					return only(fs)
				}
				return only(r.find(append(parts, "index"), "js"))
			}
		}
	case "python":
		p := im.Path
		base := ""
		if strings.HasPrefix(p, ".") {
			up := len(p) - len(strings.TrimLeft(p, "."))
			base = dir
			for ; up > 1; up-- {
				base = path.Dir(base)
			}
			p = strings.TrimLeft(p, ".")
		}
		parts := strings.FieldsFunc(p, func(c rune) bool { return c == '.' })
		look := func(parts []string) []int {
			if base != "" {
				return exact(path.Join(append([]string{base}, parts...)...))
			}
			return r.pythonRoot(dir, parts)
		}
		out := append([]int(nil), look(parts)...)
		for _, n := range im.Names { // "from pkg import module"
			if base != "" || len(parts) > 0 {
				out = append(out, look(append(append([]string(nil), parts...), n))...)
			}
		}
		return out
	case "java", "kotlin":
		parts := strings.Split(im.Path, ".")
		if parts[len(parts)-1] == "*" {
			return r.pkgs[strings.Join(parts[:len(parts)-1], ".")]
		}
		if fs := r.find(parts, "jvm"); len(fs) > 0 {
			return only(fs)
		}
		if len(parts) > 1 { // nested class, static member or Kotlin top-level
			if fs := r.find(parts[:len(parts)-1], "jvm"); len(fs) > 0 {
				return only(fs)
			}
			return r.pkgs[strings.Join(parts[:len(parts)-1], ".")]
		}
	case "csharp":
		return r.pkgs[im.Path]
	case "rust":
		parts := strings.Split(im.Path, "::")
		switch parts[0] {
		case "self":
			stem := strings.TrimSuffix(path.Base(f.Path), ".rs")
			for _, d := range []string{dir, path.Join(dir, stem)} {
				p := path.Join(append([]string{d}, parts[1:]...)...)
				if fs := append(exact(p), exact(p+"/mod")...); len(fs) > 0 {
					return fs[:1]
				}
			}
		case "crate", "super":
			for rest := parts[1:]; len(rest) > 0; rest = rest[:len(rest)-1] {
				if fs := only(r.find(rest, "rust")); fs != nil {
					return fs
				}
				if fs := only(r.find(append(append([]string(nil), rest...), "mod"), "rust")); fs != nil {
					return fs
				}
			}
		}
	}
	return nil
}

// exports returns a file and every file it re-exports, so that imports from
// an index file reach the real definition.
func (r *resolver) exports(file int) []int {
	if out, ok := r.public[file]; ok {
		return out
	}
	r.public[file] = []int{file} // also ends import cycles
	out := []int{file}
	seen := map[int]bool{file: true}
	for _, im := range r.ix.Files[file].Imports {
		if !im.Export {
			continue
		}
		for _, t := range r.module(r.ix.Files[file], im) {
			for _, x := range r.exports(t) {
				if !seen[x] {
					seen[x] = true
					out = append(out, x)
				}
			}
		}
	}
	r.public[file] = out
	return out
}

func (r *resolver) scope(fi int) *scope {
	f := r.ix.Files[fi]
	sc := &scope{file: fi, imported: map[int]bool{}, byQual: map[string][]int{}, byName: map[string][]int{}}
	for _, im := range f.Imports {
		files := r.module(f, im)
		for _, t := range files {
			sc.imported[t] = len(files) < 50 || sc.imported[t]
		}
		if fam := family(f.Lang); fam == "js" || fam == "python" {
			var all []int
			for _, t := range files {
				all = append(all, r.exports(t)...)
			}
			files = all
		}
		if im.Alias != "" {
			sc.byQual[im.Alias] = append(sc.byQual[im.Alias], files...)
		}
		for _, n := range im.Names {
			sc.byName[n] = append(sc.byName[n], files...)
			sc.byQual[n] = append(sc.byQual[n], files...)
		}
		if f.Lang == "java" || f.Lang == "kotlin" {
			sc.byName[im.Alias] = append(sc.byName[im.Alias], files...)
		}
	}
	switch f.Lang {
	case "go":
		for _, i := range r.byDir[path.Dir(f.Path)] {
			g := r.ix.Files[i]
			if g.Package == f.Package && (f.Test || !g.Test) {
				sc.near = append(sc.near, i)
			}
		}
	case "java", "kotlin", "csharp":
		sc.near = r.pkgs[f.Package]
	}
	return sc
}

func (r *resolver) resolve(sc *scope, self int, ref lang.Ref) []Edge {
	ix := r.ix
	cands := ix.byName[ref.Name]
	if len(cands) == 0 {
		return nil
	}
	f := ix.Files[sc.file]
	in := func(files []int, ownerOK func(s Sym) bool) []Edge {
		if len(files) == 0 {
			return nil
		}
		set := map[int]bool{}
		for _, x := range files {
			set[x] = true
		}
		var out []Edge
		for _, c := range cands {
			if s := ix.Syms[c]; set[s.File] && ownerOK(s) {
				out = append(out, Edge{c, true})
			}
		}
		return out
	}
	top := func(s Sym) bool { return s.Owner == "" }
	if ref.Qual == "" {
		if es := in([]int{sc.file}, top); len(es) > 0 {
			return es
		}
		if f.Lang == "java" || f.Lang == "csharp" || f.Lang == "kotlin" { // implicit this
			if self >= 0 && ix.Syms[self].Owner != "" {
				owner := ix.Syms[self].Owner
				if es := in([]int{sc.file}, func(s Sym) bool { return s.Owner == owner }); len(es) > 0 {
					return es
				}
			}
		}
		if es := in(sc.byName[ref.Name], top); len(es) > 0 {
			return es
		}
		if es := in(sc.near, top); len(es) > 0 {
			return es
		}
		if f.Lang == "csharp" || f.Lang == "rust" || f.Lang == "kotlin" || f.Lang == "python" {
			return in(keys(sc.imported), top)
		}
		return nil
	}
	if files := sc.byQual[ref.Qual]; len(files) > 0 {
		if es := in(files, func(s Sym) bool { return s.Owner == "" || s.Owner == ref.Qual }); len(es) > 0 {
			return es
		}
	}
	if self >= 0 && (ref.Qual == "this" || ref.Qual == "self" || ref.Qual == "Self" || ref.Qual == "cls") {
		owner := ix.Syms[self].Owner
		if es := in([]int{sc.file}, func(s Sym) bool { return s.Owner == owner && owner != "" }); len(es) > 0 {
			return es
		}
	}
	// Type.method, with the type in reach.
	reach := append(append([]int{sc.file}, sc.near...), keys(sc.imported)...)
	if es := in(reach, func(s Sym) bool { return s.Owner == ref.Qual }); len(es) > 0 {
		return es
	}
	// value.method: the value's type is unknown, so accept only a name that
	// is rare, and say the link is a guess.
	return r.guess(sc, reach, cands, ref.Name)
}

func (r *resolver) guess(sc *scope, reach []int, cands []int, name string) []Edge {
	fam := family(r.ix.Files[sc.file].Lang)
	set := map[int]bool{}
	for _, x := range reach {
		set[x] = true
	}
	var near, all []Edge
	for _, c := range cands {
		s := r.ix.Syms[c]
		if s.Owner == "" || family(r.ix.Files[s.File].Lang) != fam {
			continue
		}
		all = append(all, Edge{c, false})
		if set[s.File] {
			near = append(near, Edge{c, false})
		}
	}
	if len(near) == 1 {
		return near
	}
	if len(near) == 0 && len(all) == 1 && len(name) >= 6 {
		return all
	}
	return nil
}

func keys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	return out
}
