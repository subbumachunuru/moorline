package work

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Plan lists what a request has to get right, before any code is written.
type Plan struct {
	Request  string      `json:"request"`
	Places   []PlanPlace `json:"places"`
	Values   []string    `json:"values_to_decide"`
	Fixes    []string    `json:"past_fixes"`
	Cases    []string    `json:"cases"`
	Tests    []string    `json:"tests"`
	With     []string    `json:"changes_with"`
	Busy     []string    `json:"others_working_here"`
	notes    []NoteHit
	NotesIDs []string `json:"notes"`
}

// PlanPlace is existing code the request will probably touch.
type PlanPlace struct {
	ID      string   `json:"id"`
	Line    int      `json:"line"`
	Sig     string   `json:"signature"`
	Handled []string `json:"handled"` // cases it already tests for
	Open    []string `json:"open"`    // cases it may not
	UsedBy  []string `json:"used_by"`
}

// checklist holds the corner cases that people forget, by what a request is
// about. The words are matched against the request only.
var checklist = []struct {
	re    *regexp.Regexp
	cases []string
}{
	{regexp.MustCompile(`(?i)\b(pay|paid|payment|charg|refund|invoice|bill|price|discount|coupon|checkout|subscri|money|total|tax|amount)`), []string{
		"The same request arrives twice (a retry or a double click): is the money moved once?",
		"The payment provider times out: is it known afterwards whether the money moved?",
		"Amounts that do not divide evenly, zero, more than was paid, and other currencies.",
	}},
	{regexp.MustCompile(`(?i)\b(cancel|undo|revert|approv|reject|archiv|publish|status|state|workflow|transition|clos|reopen)`), []string{
		"It is already in that state, or in one that does not allow the step.",
		"Two people act on the same thing at once.",
		"What was already sent, shipped or charged by then.",
	}},
	{regexp.MustCompile(`(?i)\b(delet|remov|purg|clean|drop|wipe)`), []string{
		"Things that still point to what was deleted.",
		"It was deleted already, or by someone else a moment ago.",
		"Can it be brought back, and who may do this?",
	}},
	{regexp.MustCompile(`(?i)\b(login|log in|sign.?in|sign.?up|auth|password|session|token|permission|role|invite|access|2fa|sso)`), []string{
		"Someone who is signed in, but may not see this particular item.",
		"An expired, reused or changed token, and a user who lost access meanwhile.",
		"Many wrong tries in a row, and messages that reveal who has an account.",
	}},
	{regexp.MustCompile(`(?i)\b(upload|attach|import|csv|file|excel|export|download|image|photo|avatar|pdf)`), []string{
		"An empty file, a huge one, the wrong type under a right name, and one cut off halfway.",
		"Names with spaces, accents, slashes or .. in them.",
		"Rows that are broken or doubled: is the rest kept or undone?",
	}},
	{regexp.MustCompile(`(?i)\b(email|mail|notif|sms|messag|webhook|push|alert|remind)`), []string{
		"Sending fails halfway: who got it, and does a retry send it twice?",
		"People who opted out, have no address, or were deleted.",
		"It is sent, and then the change it speaks of is rolled back.",
	}},
	{regexp.MustCompile(`(?i)\b(search|list|filter|sort|page|paginat|report|dashboard|feed|table|quer)`), []string{
		"No results, one result, and far more than fit in memory.",
		"Items added or removed while someone pages through.",
		"Equal sort keys, missing values, and letters from other languages.",
	}},
	{regexp.MustCompile(`(?i)\b(date|time|schedul|calendar|cron|expir|deadline|daily|week|month|remind|timezone|recurr)`), []string{
		"Other time zones, and the days when the clock changes.",
		"Month ends, leap days, and a start that is after the end.",
		"The job did not run for a while: does it catch up, once or many times?",
	}},
	{regexp.MustCompile(`(?i)\b(cach|sync|queue|job|worker|background|retry|concurren|parallel|lock|stream|batch)`), []string{
		"The same item is handled twice, or in another order.",
		"It stops halfway: what is left behind, and what picks it up?",
		"Old data is served after a change: for how long, and who notices?",
	}},
	{regexp.MustCompile(`(?i)\b(api|endpoint|route|request|integrat|client|fetch|http|graphql|rest)\b`), []string{
		"The other side is slow, down, or answers with something unexpected.",
		"Missing, empty, extra and wrongly typed fields.",
		"Old clients that do not know about the change.",
	}},
	{regexp.MustCompile(`(?i)\b(migrat|schema|column|database|rename|index)`), []string{
		"Old rows that lack the new value.",
		"The old version of the code runs next to the new one while this is rolled out.",
		"Going back after something went wrong.",
	}},
	{regexp.MustCompile(`(?i)\b(pars|format|convert|encod|decod|valid|regex|string|text|input|form)`), []string{
		"Empty input, only spaces, very long input, and characters outside plain English.",
		"Input that is nearly right: how is the user told what to change?",
	}},
}

var always = []string{
	"Nothing to work on, exactly one, and very many.",
	"A step in the middle fails: what is already done, and is it safe to try again?",
}

// Plan gathers what the code, its history and the project's notes say about
// the corner cases of a request.
func (p *Project) Plan(request string) *Plan {
	pl := &Plan{Request: request}
	hits := p.Ix.Search(request, index.Full, 8)
	files := map[int]bool{}
	var main []int
	for i, h := range hits {
		if f := p.Ix.Files[h.File]; i < 5 && h.Score >= hits[0].Score*0.35 && !f.Test && f.Lang != "text" {
			files[h.File] = true
			main = append(main, h.File)
		}
	}
	picked := map[int]bool{}
	for i, f := range main {
		src, err := p.File(p.Ix.Files[f].Path)
		if err != nil {
			continue
		}
		qs := map[string][]string{}
		for _, q := range lang.Questions(p.Ix.Files[f].Path, src, nil) {
			qs[q.Sym] = append(qs[q.Sym], HideSecrets(fmt.Sprintf("L%d %s", q.Line, q.Text)))
		}
		n := 0
		for _, id := range p.Ix.BestSymbols(f, request, 6) {
			s := p.Ix.Syms[id]
			if (s.Kind != "func" && s.Kind != "method") || n == 3 || (i > 1 && n == 1) || picked[id] {
				continue
			}
			n++
			picked[id] = true
			pp := PlanPlace{ID: p.Ix.ID(id), Line: s.Line, Sig: s.Sig, Handled: lang.Handled(p.Ix.Files[f].Path, src, s.Qual()), Open: qs[s.Qual()]}
			pp.Handled = pp.Handled[:min(4, len(pp.Handled))]
			pp.Open = pp.Open[:min(3, len(pp.Open))]
			for _, c := range p.Callers([]int{id}, 1) {
				if !c.Test {
					pp.UsedBy = append(pp.UsedBy, c.ID)
				}
			}
			pl.Places = append(pl.Places, pp)
		}
	}
	pl.Values = p.valuesNear(files, picked, request)

	seen := map[string]bool{}
	tests := map[string]bool{}
	for _, f := range main {
		path := p.Ix.Files[f].Path
		for _, s := range p.Ix.Hist.Fixes[path] {
			if !seen[s] && len(pl.Fixes) < 6 {
				seen[s] = true
				pl.Fixes = append(pl.Fixes, s+" ("+path+")")
			}
		}
		for _, t := range p.testsFor(f) {
			if !tests[t] && len(pl.Tests) < 5 {
				tests[t] = true
				pl.Tests = append(pl.Tests, t)
			}
		}
		for _, pt := range p.Ix.Hist.Partners(path) {
			if i, ok := p.Ix.ByPath[pt.Path]; ok && !files[i] && !p.Ix.Files[i].Test && !seen[pt.Path] && len(pl.With) < 4 {
				seen[pt.Path] = true
				pl.With = append(pl.With, pt.Path)
			}
		}
	}
	for _, c := range checklist {
		if c.re.MatchString(request) && len(pl.Cases) < 9 {
			for _, x := range c.cases {
				if !seen[x] {
					seen[x] = true
					pl.Cases = append(pl.Cases, x)
				}
			}
		}
	}
	pl.Cases = append(pl.Cases, always...)
	if peers, err := p.Busy(main); err == nil {
		pl.Busy = peers
	}
	for _, h := range p.NotesFor(request, hits, 5) {
		pl.notes = append(pl.notes, h)
		pl.NotesIDs = append(pl.NotesIDs, h.Note.ID)
	}
	return pl
}

// valuesNear lists enums and unions that the chosen code works with. New
// behaviour has to say what it does for each value.
func (p *Project) valuesNear(files, picked map[int]bool, request string) []string {
	words := map[string]bool{}
	for _, w := range lang.Words(request) {
		words[w] = true
	}
	near2 := map[string]bool{}
	for k := range picked {
		for _, r := range p.Ix.Syms[k].Refs {
			for _, id := range p.Ix.Named(r.Name) {
				if t := p.Ix.Syms[id]; t.Kind == "type" || t.Kind == "class" {
					for _, r := range t.Refs {
						near2[r.Name] = true
					}
				}
			}
		}
	}
	type v struct {
		text  string
		score int
	}
	var out []v
	add := func(name, path string, members []string, file int) {
		if len(members) < 2 || len(members) > 12 || p.Ix.Files[file].Test {
			return
		}
		n := 0
		for k := range picked {
			for _, r := range p.Ix.Syms[k].Refs {
				if r.Name == name || r.Qual == name || has(members, r.Name) {
					n += 3
					break
				}
			}
		}
		if near2[name] { // Order has a field of type Status
			n += 2
		}
		if files[file] {
			n++
		}
		for _, w := range lang.Words(name + " " + strings.Join(members, " ")) {
			if words[w] {
				n += 2
				break
			}
		}
		if n < 3 {
			return
		}
		var bare []string
		for _, m := range members {
			bare = append(bare, strings.Trim(m, "\"'`"))
		}
		out = append(out, v{fmt.Sprintf("%s (%s): %s", name, path, strings.Join(bare, ", ")), n})
	}
	for i := range p.Ix.Files {
		near := files[i]
		for f := range files {
			near = near || p.Ix.Deps[f][i] > 0
		}
		if !near {
			continue
		}
		groups := map[string][]string{}
		for _, id := range p.Ix.SymbolsOf(i) {
			s := p.Ix.Syms[id]
			if isValues(s.Symbol) {
				add(s.Name, p.Ix.Files[i].Path, s.Members, i)
			}
			if s.Group != "" {
				groups[s.Group] = append(groups[s.Group], s.Name)
			}
		}
		for g, m := range groups {
			add(g, p.Ix.Files[i].Path, m, i)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].score > out[b].score || out[a].score == out[b].score && out[a].text < out[b].text
	})
	var l []string
	for _, x := range out[:min(4, len(out))] {
		l = append(l, x.text)
	}
	return l
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Text renders a plan.
func (pl *Plan) Text() string {
	var b strings.Builder
	if len(pl.Places) > 0 {
		b.WriteString("Code this will probably touch:\n")
		for _, x := range pl.Places {
			fmt.Fprintf(&b, "%s  L%d\n  %s\n", x.ID, x.Line, x.Sig)
			if len(x.Handled) > 0 {
				fmt.Fprintf(&b, "  stops early if: %s\n", strings.Join(x.Handled, "; "))
			}
			for _, q := range x.Open {
				fmt.Fprintf(&b, "  ? %s\n", q)
			}
			if len(x.UsedBy) > 0 {
				fmt.Fprintf(&b, "  used by: %s\n", some(x.UsedBy, 4))
			}
		}
	} else {
		b.WriteString("No existing code matches these words, so this list is general.\n")
	}
	section := func(title string, l []string) {
		if len(l) > 0 {
			fmt.Fprintf(&b, "\n%s\n  %s\n", title, strings.Join(l, "\n  "))
		}
	}
	section("Decide what happens for each of these values:", pl.Values)
	section("Bugs fixed here before. Do not bring them back:", pl.Fixes)
	section("Corner cases to settle and test:", pl.Cases)
	section("Tests to extend:", pl.Tests)
	section("Usually changes too:", pl.With)
	section("Others are changing this code now:", pl.Busy)
	if len(pl.notes) > 0 {
		b.WriteString("\nNotes from this project:\n")
		for _, h := range pl.notes {
			b.WriteString(renderNote(h, false))
		}
	}
	b.WriteString("\nAnswer each point before coding: handled, cannot happen, or ask the person who wants this.\n")
	return b.String()
}
