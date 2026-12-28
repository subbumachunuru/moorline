package index

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/subbumachunuru/moorline/internal/lang"
)

// An area is a folder with enough code to be worth a summary of its own.
const (
	areaFiles = 3
	areaLines = 400
)

// Areas splits the project's code, without its tests, into areas. Each file
// belongs to the nearest folder that is large enough; what is left over
// belongs to the top folder, ".".
func (ix *Index) Areas() map[string][]int {
	if ix.areas != nil {
		return ix.areas
	}
	in := map[string][]int{}
	for i, f := range ix.Files {
		if !f.Test && f.Lang != "text" {
			d := path.Dir(f.Path)
			in[d] = append(in[d], i)
		}
	}
	var dirs []string
	for d := range in {
		dirs = append(dirs, d)
	}
	// The deepest folders come first, so small ones can join their parent.
	// The top folder is above all others.
	depth := func(d string) int {
		if d == "." {
			return -1
		}
		return strings.Count(d, "/")
	}
	sort.Slice(dirs, func(i, j int) bool {
		a, b := depth(dirs[i]), depth(dirs[j])
		return a > b || a == b && dirs[i] < dirs[j]
	})
	out := map[string][]int{}
	for len(dirs) > 0 {
		d := dirs[0]
		dirs = dirs[1:]
		lines := 0
		for _, i := range in[d] {
			lines += ix.Files[i].Lines
		}
		if d == "." || len(in[d]) >= areaFiles || lines >= areaLines {
			sort.Ints(in[d])
			out[d] = in[d]
			continue
		}
		up := path.Dir(d)
		if _, ok := in[up]; !ok {
			// Keep the order: every folder at least as deep was handled.
			at := sort.Search(len(dirs), func(k int) bool {
				a, b := depth(dirs[k]), depth(up)
				return a < b || a == b && dirs[k] >= up
			})
			dirs = append(dirs[:at], append([]string{up}, dirs[at:]...)...)
		}
		in[up] = append(in[up], in[d]...)
	}
	ix.areas = out
	return out
}

// AreaOf finds the area a file belongs to, or "".
func (ix *Index) AreaOf(file int) string {
	for d := path.Dir(ix.Files[file].Path); ; d = path.Dir(d) {
		for _, i := range ix.Areas()[d] {
			if i == file {
				return d
			}
		}
		if d == "." || d == "/" {
			return ""
		}
	}
}

// AreaPrint changes when an area gains or loses a file or a public name, and
// not when code inside it changes: a summary stays true through that. It is
// "" when there is no such area.
func (ix *Index) AreaPrint(dir string) string {
	files, ok := ix.Areas()[dir]
	if !ok || len(files) == 0 {
		return ""
	}
	var parts []string
	for _, i := range files {
		f := ix.Files[i]
		parts = append(parts, f.Path)
		for _, id := range ix.bySym[i] {
			if s := ix.Syms[id]; s.Kind != "var" && Public(f.Lang, s.Symbol) {
				parts = append(parts, f.Path+"#"+s.Qual())
			}
		}
	}
	sort.Strings(parts)
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(h[:])[:10]
}

// Public reports whether code outside a file's own package can use a symbol,
// as far as its declaration tells.
func Public(l string, s *lang.Symbol) bool {
	switch l {
	case "go":
		return unicode.IsUpper([]rune(s.Name + "a")[0])
	case "rust":
		return strings.Contains(" "+s.Sig, " pub")
	case "java", "kotlin", "csharp":
		return !strings.Contains(" "+s.Sig, " private ")
	}
	return !strings.HasPrefix(s.Name, "_") && !strings.HasPrefix(s.Name, "#")
}
