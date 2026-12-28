package index

import (
	"math"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/subbumachunuru/moorline/internal/lang"
)

// Mode selects which signals rank files. The partial modes exist so that
// "moor eval" can show what each signal adds.
type Mode int

const (
	TextOnly Mode = iota
	WithHistory
	Full
)

// Hit is one ranked file.
type Hit struct {
	File  int
	Score float64
	Why   []string
}

type searcher struct {
	docs    []map[string]float64 // code words, weighted by where they occur
	lens    []float64
	avg     float64
	df      map[string]int
	hist    []map[string]float64
	histLen []float64
	histAvg float64
	histDF  map[string]int
}

const (
	nameWeight    = 3.0
	pathWeight    = 5.0
	historyWeight = 1.0
	spreadWeight  = 0.15
)

func (ix *Index) searcher() *searcher {
	if ix.search != nil {
		return ix.search
	}
	s := &searcher{df: map[string]int{}, histDF: map[string]int{}}
	nHist := 0
	for _, f := range ix.Files {
		d := make(map[string]float64, len(f.Text))
		for w, n := range f.Text {
			d[w] += float64(n)
		}
		for w, n := range f.Names {
			d[w] += nameWeight * float64(n)
		}
		for _, w := range lang.Words(strings.TrimSuffix(f.Path, path.Ext(f.Path))) {
			d[w] += pathWeight
		}
		l := 0.0
		for w, n := range d {
			l += n
			s.df[w]++
		}
		s.docs, s.lens = append(s.docs, d), append(s.lens, l)
		s.avg += l
		h := ix.Hist.Words[f.Path]
		hl := 0.0
		for w, n := range h {
			hl += n
			s.histDF[w]++
		}
		if hl > 0 {
			nHist++
		}
		s.hist, s.histLen = append(s.hist, h), append(s.histLen, hl)
		s.histAvg += hl
	}
	s.avg /= math.Max(1, float64(len(ix.Files)))
	s.histAvg /= math.Max(1, float64(nHist))
	ix.search = s
	return s
}

func bm25(tf, l, avg float64, df, n int) float64 {
	if tf <= 0 || avg <= 0 {
		return 0
	}
	const k, b = 1.2, 0.3
	idf := math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
	return idf * tf * (k + 1) / (tf + k*(1-b+b*l/avg))
}

// Search ranks files for a request written in plain words.
func (ix *Index) Search(query string, mode Mode, limit int) []Hit {
	s := ix.searcher()
	n := len(ix.Files)
	terms := map[string]float64{}
	asTyped := map[string]string{}
	for _, raw := range strings.Fields(query) {
		for _, w := range lang.Words(raw) {
			terms[w] = 1
			asTyped[w] = strings.ToLower(strings.TrimFunc(raw, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
		}
	}
	wantsTests := terms["test"] > 0 || terms["spec"] > 0
	hits := make([]Hit, n)
	top := 0.0
	for i := range hits {
		hits[i].File = i
		type part struct {
			w string
			v float64
		}
		var parts []part
		hist := 0.0
		for w := range terms {
			v := bm25(s.docs[i][w], s.lens[i], s.avg, s.df[w], n)
			if v > 0 {
				parts = append(parts, part{w, v})
				hits[i].Score += v
			}
			if mode >= WithHistory {
				hist += bm25(s.hist[i][w], s.histLen[i], s.histAvg, s.histDF[w], n)
			}
		}
		hits[i].Score += historyWeight * hist
		sort.Slice(parts, func(a, b int) bool {
			if parts[a].v != parts[b].v {
				return parts[a].v > parts[b].v
			}
			return parts[a].w < parts[b].w
		})
		if len(parts) > 0 {
			var ws []string
			for _, p := range parts[:min(3, len(parts))] {
				if t := asTyped[p.w]; !contains(ws, t) {
					ws = append(ws, t)
				}
			}
			hits[i].Why = append(hits[i].Why, "matches "+strings.Join(ws, ", "))
		}
		if hist > 0 && historyWeight*hist > 0.3*hits[i].Score {
			hits[i].Why = append(hits[i].Why, "past commits use these words")
		}
		if ix.Files[i].Test && !wantsTests {
			hits[i].Score *= 0.5
		}
		if ix.Files[i].Lang == "text" {
			hits[i].Score *= 0.6
			if b := strings.ToLower(ix.Files[i].Path); strings.Contains(b, "changelog") || strings.Contains(b, "history.") {
				hits[i].Score *= 0.4 // mentions everything, explains nothing
			}
		}
		top = math.Max(top, hits[i].Score)
	}
	if top == 0 {
		top = 1
	}
	for i := range hits {
		hits[i].Score /= top
	}
	ix.boostNamed(query, hits)
	if mode == Full {
		ix.spread(hits)
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].Score > hits[b].Score })
	for len(hits) > 0 && hits[len(hits)-1].Score <= 0 {
		hits = hits[:len(hits)-1]
	}
	return hits[:min(limit, len(hits))]
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// boostNamed lifts files that the request names outright, by path or by a
// symbol written the way code writes it.
func (ix *Index) boostNamed(query string, hits []Hit) {
	raw := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_./-$", r)
	})
	for _, t := range raw {
		t = strings.Trim(t, "./-")
		if strings.Contains(t, ".") || strings.Contains(t, "/") {
			for i, f := range ix.Files {
				if f.Path == t || strings.HasSuffix(f.Path, "/"+t) {
					hits[i].Score += 1
					hits[i].Why = append([]string{"named in the request"}, hits[i].Why...)
				}
			}
		}
		for _, name := range strings.Split(t, ".") {
			if !looksLikeCode(name) {
				continue
			}
			ids := ix.byName[name]
			for k, id := range ids {
				if k >= 5 {
					break
				}
				i := ix.Syms[id].File
				hits[i].Score += 0.8 / float64(len(ids))
				if why := "defines " + name; !contains(hits[i].Why, why) {
					hits[i].Why = append([]string{why}, hits[i].Why...)
				}
			}
		}
	}
}

// looksLikeCode is true for camelCase, snake_case and PascalCase compounds,
// which people rarely type unless they mean the symbol.
func looksLikeCode(s string) bool {
	if strings.Contains(strings.Trim(s, "_"), "_") {
		return true
	}
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) && strings.IndexFunc(s, unicode.IsLower) >= 0 {
			return true
		}
	}
	return false
}

// spread passes part of each strong file's score to its neighbours in the
// graph, so code that is central to the request but words it differently
// still surfaces.
func (ix *Index) spread(hits []Hit) {
	order := make([]int, len(hits))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return hits[order[a]].Score > hits[order[b]].Score })
	gain := make([]float64, len(hits))
	from := make([]int, len(hits))
	best := make([]float64, len(hits))
	for _, i := range order[:min(12, len(order))] {
		links := map[int]float64{}
		for j, w := range ix.Deps[i] {
			links[j] += math.Min(w, 4)
		}
		for j, w := range ix.Users[i] {
			links[j] += 0.7 * math.Min(w, 4)
		}
		for _, p := range ix.Hist.Partners(ix.Files[i].Path) {
			if j, ok := ix.ByPath[p.Path]; ok {
				links[j] += 4 * float64(p.Shared) / float64(p.Total)
			}
		}
		total := 0.0
		for _, w := range links {
			total += w
		}
		for j, w := range links {
			g := hits[i].Score * w / math.Sqrt(total) / 2
			// A hub that everything uses is not news.
			g /= math.Sqrt(1 + float64(len(ix.Users[j]))/8)
			gain[j] += g
			if g > best[j] {
				best[j], from[j] = g, i
			}
		}
	}
	for j, g := range gain {
		if g == 0 {
			continue
		}
		add := spreadWeight * math.Min(g, 1.5)
		if ix.Files[j].Test {
			add *= 0.5
		}
		if add > hits[j].Score*0.5 {
			hits[j].Why = append(hits[j].Why, "linked to "+path.Base(ix.Files[from[j]].Path))
		}
		hits[j].Score += add
	}
}

// SymHit is one ranked symbol.
type SymHit struct {
	Sym   int
	Score float64
}

// kindWeight favours code that runs: that is what most requests change.
var kindWeight = map[string]float64{"func": 1, "method": 1, "class": 0.25, "type": 0.25, "var": 0.15}

// Symbols ranks symbols across all the files that hits found, best first. A
// symbol counts for the words it shares with the request, for how well its
// file fits, and for being used by another symbol that fits.
//
// Long functions change more often, so long says how much length counts: 1
// for a list of names, where each costs the same, and 0 to print the code.
//
// Two ideas did not help and are left out on purpose: matching the words in
// function bodies, and the words of each function's own past commits.
func (ix *Index) Symbols(query string, hits []Hit, long float64) []SymHit {
	terms := queryTerms(query)
	wantsTests := terms["test"] || terms["spec"]
	score := map[int]float64{}
	for _, h := range hits {
		if f := ix.Files[h.File]; f.Lang == "text" || f.Test && !wantsTests {
			continue
		}
		for _, id := range ix.bySym[h.File] {
			s := ix.Syms[id]
			fit := ix.match(id, query, terms, 2) + 0.5 + long*math.Log(1+float64(s.End-s.Line))
			score[id] = kindWeight[s.Kind] * fit * math.Pow(0.15+h.Score, 1.5)
		}
	}
	list := sorted(score)
	gain := map[int]float64{}
	for _, x := range list[:min(15, len(list))] {
		for _, e := range ix.Out[x.Sym] {
			if _, ok := score[e.To]; ok && e.To != x.Sym {
				gain[e.To] = math.Max(gain[e.To], 0.1*x.Score)
			}
		}
	}
	for id, g := range gain {
		score[id] += g
	}
	return sorted(score)
}

func sorted(score map[int]float64) []SymHit {
	list := make([]SymHit, 0, len(score))
	for id, v := range score {
		if v > 0 {
			list = append(list, SymHit{id, v})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Score > list[j].Score || list[i].Score == list[j].Score && list[i].Sym < list[j].Sym
	})
	return list
}

func queryTerms(query string) map[string]bool {
	terms := map[string]bool{}
	for _, w := range lang.Words(query) {
		terms[w] = true
	}
	return terms
}

// match scores the words a symbol shares with a request. uses is the weight
// of the names it uses.
func (ix *Index) match(id int, query string, terms map[string]bool, uses float64) float64 {
	df := ix.searcher().df
	sym := ix.Syms[id]
	got := map[string]float64{}
	add := func(text string, w float64) {
		for _, t := range lang.Words(text) {
			if terms[t] {
				got[t] = math.Max(got[t], w)
			}
		}
	}
	add(sym.Name, 4)
	add(sym.Owner, 1)
	add(sym.Doc, 2)
	for _, r := range sym.Refs {
		add(r.Name, uses)
	}
	v := 0.0
	for _, t := range sortedKeys(got) { // in a fixed order, so sums never differ
		v += got[t] * math.Log(1+float64(len(ix.Files))/float64(1+df[t]))
	}
	if looksLikeCode(sym.Name) && strings.Contains(query, sym.Name) {
		v += 50
	}
	return v
}

func sortedKeys(m map[string]float64) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// BestSymbols picks the symbols of a file that match a request, best first.
func (ix *Index) BestSymbols(file int, query string, limit int) []int {
	terms := queryTerms(query)
	score := map[int]float64{}
	for _, id := range ix.bySym[file] {
		score[id] = ix.match(id, query, terms, 1)
		if ix.Syms[id].Kind == "var" {
			score[id] *= 0.5
		}
	}
	list := sorted(score)
	var out []int
	for _, x := range list[:min(limit, len(list))] {
		if x.Score >= list[0].Score*0.2 {
			out = append(out, x.Sym)
		}
	}
	return out
}
