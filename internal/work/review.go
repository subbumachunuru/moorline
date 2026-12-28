package work

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// Review says which parts of a change deserve attention, why, and what to
// ask about them. It finds leads. It does not judge the change.
type Review struct {
	Base      string       `json:"base"`
	Head      string       `json:"head"` // "" for the working tree
	Risk      string       `json:"risk"` // low, medium, high or critical
	Why       []string     `json:"why"`
	Reviewers int          `json:"reviewers"` // independent reviews worth having
	Files     int          `json:"files"`
	Functions int          `json:"functions"`
	Added     int          `json:"added_lines"`
	Items     []ReviewItem `json:"items"`
	General   []Finding    `json:"general"` // findings about the change as a whole
	Notes     []string     `json:"notes"`
	Quiet     []string     `json:"low_risk"`

	delta *Delta // what the change was read from
}

// ReviewItem is one changed piece of code.
type ReviewItem struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Line      int       `json:"line,omitempty"`
	Change    string    `json:"change"`
	Score     int       `json:"score"`
	Why       []string  `json:"why"`
	Findings  []Finding `json:"findings"`
	Questions []string  `json:"questions"`
	UsedBy    int       `json:"used_by"`
	Tests     []string  `json:"tests"`
	Uncovered string    `json:"uncovered_lines,omitempty"`
}

// weight is how much each kind of finding adds to the risk.
var weight = map[string]int{"secret": 60, "access": 45, "rule": 30, "errors": 20, "guard": 20, "await": 20, "missed": 20, "callers": 20,
	"logic": 18, "boundary": 15, "cleanup": 15, "leftover": 15, "test": 10, "copy": 5, "require": 10, "env": 5, "stale-note": 5, "name": 40}

var topics = []struct {
	name  string
	re    *regexp.Regexp
	score int
}{
	{"money", regexp.MustCompile(`(?i)(payment|payout|refund|charge|invoice|billing|checkout|price|ledger|wallet|payroll)`), 15},
	{"sign-in or permissions", regexp.MustCompile(`(?i)(\bauth|[^a-z]auth|authent|authori[sz]|login|password|passwd|permission|oauth|\bjwt|session|csrf|credential|\brbac|accesscontrol|access_token|refreshtoken)`), 15},
	{"encryption", regexp.MustCompile(`(?i)(crypto|encrypt|decrypt|cipher|hmac|keystore)`), 15},
	{"removing data", regexp.MustCompile(`(?i)(^|[._#])(delete|destroy|purge|truncate|wipe|erase)`), 10},
	{"things that run at the same time", regexp.MustCompile(`(?i)(mutex|semaphore|deadlock|concurren|\block|[^bc]lock(er|ing)?$)`), 10},
}

// delicate lists files that are not code but can break a lot.
var delicate = []struct {
	re       *regexp.Regexp
	what     string
	question string
	score    int
}{
	{regexp.MustCompile(`(?i)(^|/)(migrations?|migrate|alembic)/.*\.(sql|py|rb|js|ts|go|kt|java)$|\.sql$`), "changes the database", "Can the old version of the code run while this is applied, can it be undone, and how long does it lock a large table?", 25},
	{regexp.MustCompile(`(^|/)\.github/workflows/|(^|/)\.gitlab-ci|(^|/)Jenkinsfile`), "changes the build or release", "Which secrets can this reach, and can a pull request from a stranger start it?", 15},
	{regexp.MustCompile(`\.(tf|tfvars)$|(^|/)(k8s|helm|charts|deploy)/`), "changes what runs in production", "Does applying this replace or delete anything that holds data?", 20},
	{regexp.MustCompile(`(^|/)\.gitattributes$`), "changes how git shows files", "Does it hide files from diffs and reviews? -diff, binary and linguist-generated all do.", 15},
	{regexp.MustCompile(`(^|/)(Dockerfile|docker-compose)[^/]*$`), "changes the container", "Are versions fixed, and does it still run without root?", 8},
	{regexp.MustCompile(`(^|/)(package\.json|go\.mod|requirements[^/]*\.txt|pyproject\.toml|Cargo\.toml|pom\.xml|build\.gradle(\.kts)?)$`), "may change what the project depends on", "Is every new package needed, maintained, and the one you meant rather than a lookalike name?", 8},
}

// Review looks at everything that changed since base.
func (p *Project) Review(base string, cov *Coverage) (*Review, error) {
	d, err := Between(p.Repo, base, p.Commit, nil)
	if err != nil {
		return nil, err
	}
	added, err := p.Repo.Added(base, p.Commit)
	if err != nil {
		return nil, err
	}
	rv := &Review{Base: base, Head: p.Commit, Files: len(d.Files)}
	if edited, before := p.notesEdited(base); len(edited) > 0 {
		// A change must not loosen the rules it is checked against. New
		// notes only add rules, so they are left alone.
		p.setNotes(notes.LoadTexts(before))
		rv.General = append(rv.General, Finding{Level: "warn", Kind: "rules-edited",
			Text: "this change edits the project's notes or rules: " + some(edited, 6) + ". It was checked against them as they were before. Review that edit on its own."})
	}
	early := p.addedHere(base)
	items := map[string]*ReviewItem{}
	item := func(id, path string, line int, change string) *ReviewItem {
		it := items[id]
		if it == nil {
			it = &ReviewItem{ID: lang.ShowPath(id), Path: path, Line: line, Change: change}
			items[id] = it
		}
		return it
	}
	own := p.ownSubjects(base)

	ids := map[string]int{}
	for _, c := range d.Symbols {
		if lang.IsTest(c.Path) || c.Kind == Removed {
			continue
		}
		fi, ok := p.Ix.ByPath[c.Path]
		if !ok {
			continue
		}
		for _, id := range p.Ix.SymbolsOf(fi) {
			if s := p.Ix.Syms[id]; s.Qual() == c.Sym {
				item(c.ID(), c.Path, s.Line, string(c.Kind))
				ids[c.ID()] = id
				break
			}
		}
	}
	// A class whose method changed has "changed" too. Keep the method.
	for id, it := range items {
		k := ids[id]
		if s := p.Ix.Syms[k]; s.Kind == "class" || s.Kind == "type" {
			for other := range items {
				if strings.HasPrefix(other, id+".") && it.Change != string(Added) {
					delete(items, id)
					break
				}
			}
		}
	}
	rv.Functions = len(items)

	for _, f := range p.checkDelta(d, added, false) {
		if f.Kind == "untested" {
			continue // said for each item below
		}
		if f.Path == "" {
			rv.General = append(rv.General, f)
			continue
		}
		for _, n := range early {
			if keep := p.Dismissed; f.Kind == n.Finding {
				p.Dismissed = []*notes.Note{n}
				if p.dismissal(f) != nil {
					f.Text += " (this change dismisses it: " + n.Title + ")"
				}
				p.Dismissed = keep
			}
		}
		id := f.Path
		if f.Sym != "" {
			id += "#" + f.Sym
		} else if f.Line > 0 {
			id = p.symbolAt(f.Path, f.Line)
		}
		it := items[id]
		if it == nil {
			it = item(id, f.Path, f.Line, "changed")
		}
		it.Findings = append(it.Findings, f)
	}
	for _, f := range d.Files {
		rv.Added += len(added[f])
		for _, x := range delicate {
			if x.re.MatchString(f) && len(added[f]) > 0 {
				it := item(f, f, 0, "changed")
				it.Score += x.score
				it.Why = append(it.Why, x.what)
				it.Questions = append(it.Questions, x.question)
				break
			}
		}
	}

	questions := map[string]map[string][]string{}
	for _, it := range items {
		p.score(it, ids, added[it.Path], own, cov)
		if questions[it.Path] == nil {
			questions[it.Path] = p.questions(it.Path, d, items, added[it.Path])
		}
		for _, n := range about(p.Notes, it.ID) {
			if n.Type == notes.Lesson && !p.claims[n.ID] {
				it.Score += 5
				it.Questions = append(it.Questions, "Lesson from before: "+lang.Short(n.Title, 160)+" ("+n.ID+")")
			}
		}
		_, sym, _ := strings.Cut(it.ID, "#")
		qs := questions[it.Path][sym]
		it.Questions = append(it.Questions, qs[:min(4, len(qs))]...)
		it.Score += 2 * min(4, len(qs))
	}
	p.sum(rv, items)
	for i := range rv.Items {
		rv.Items[i].Path = lang.ShowPath(rv.Items[i].Path)
	}
	rv.delta = d
	rv.fill()
	for _, n := range p.Notes {
		for _, f := range d.Files {
			if n.AnchoredIn(f) || (len(n.Scope) > 0 && n.Covers(f)) {
				t := lang.Short(n.Title, 160) + " (" + n.ID + ")"
				if p.claims[n.ID] {
					t += " [added by this change]"
				}
				rv.Notes = append(rv.Notes, t)
				break
			}
		}
	}
	return rv, nil
}

// notesEdited lists the notes that a change edits or removes, and all notes
// as they were at base.
func (p *Project) notesEdited(base string) (edited []string, before map[string]string) {
	files, err := p.Repo.Changed(base, p.Commit)
	if err != nil {
		return nil, nil
	}
	es, err := p.Repo.Tree(base)
	if err != nil {
		return nil, nil
	}
	before = map[string]string{}
	var blobs []string
	for _, e := range es {
		if dir, name := path.Split(e.Path); dir == notes.Dir+"/" && strings.HasSuffix(name, ".md") {
			before[name] = e.Blob
			blobs = append(blobs, e.Blob)
		}
	}
	var changed []string
	for _, f := range files {
		if dir, name := path.Split(f); dir == notes.Dir+"/" && before[name] != "" && name != "README.md" {
			changed = append(changed, f)
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	text, _ := p.Repo.Blobs(blobs)
	for name, blob := range before {
		before[name] = string(text[blob])
	}
	// The summary of an area takes no part in a review, so it can be reworded
	// freely, as long as it does not turn into something else.
	area := func(name, text string) bool {
		n, err := notes.Parse(strings.TrimSuffix(name, ".md"), text)
		return err == nil && n.Type == notes.Area
	}
	for _, f := range changed {
		now, err := p.File(f)
		if name := path.Base(f); area(name, before[name]) && (err != nil || area(name, string(now))) {
			continue
		}
		edited = append(edited, f)
	}
	return edited, before
}

// addedHere finds the notes that the change itself adds. Its dismissals are
// taken out of use and returned: the author of a change must not clear their
// own findings, but a reviewer should see the reason they give. Other new
// notes are remembered as claims, so that nobody takes them for something the
// project knew before. New rules count, because they only ask for more.
func (p *Project) addedHere(base string) []*notes.Note {
	p.early, p.claims = nil, map[string]bool{}
	files, err := p.Repo.Changed(base, p.Commit)
	if err != nil {
		return nil
	}
	es, err := p.Repo.Tree(base)
	if err != nil {
		return nil
	}
	had := map[string]bool{}
	for _, e := range es {
		had[e.Path] = true
	}
	for _, f := range files {
		if dir, name := path.Split(f); dir == notes.Dir+"/" && !had[f] {
			p.claims[strings.TrimSuffix(name, ".md")] = true
		}
	}
	var old []*notes.Note
	for _, n := range p.Dismissed {
		if p.claims[n.ID] {
			p.early = append(p.early, n)
		} else {
			old = append(old, n)
		}
	}
	p.Dismissed = old
	return p.early
}

// fill replaces missing lists, so that JSON readers get [] and not null.
func (rv *Review) fill() {
	str := func(l *[]string) {
		if *l == nil {
			*l = []string{}
		}
	}
	for _, l := range []*[]string{&rv.Why, &rv.Notes, &rv.Quiet} {
		str(l)
	}
	if rv.Items == nil {
		rv.Items = []ReviewItem{}
	}
	if rv.General == nil {
		rv.General = []Finding{}
	}
	for i := range rv.Items {
		it := &rv.Items[i]
		for _, l := range []*[]string{&it.Why, &it.Questions, &it.Tests} {
			str(l)
		}
		if it.Findings == nil {
			it.Findings = []Finding{}
		}
	}
}

// ownSubjects are the messages of the commits under review. They do not
// count as past bug fixes.
func (p *Project) ownSubjects(base string) map[string]bool {
	to := p.Commit
	if to == "" {
		to = "HEAD"
	}
	m := map[string]bool{}
	if out, err := p.Repo.Run("log", "--format=%s", base+".."+to); err == nil {
		for _, l := range strings.Split(out, "\n") {
			m[lang.Clean(l)] = true
		}
	}
	return m
}

// symbolAt names the innermost definition around a line.
func (p *Project) symbolAt(path string, line int) string {
	fi, ok := p.Ix.ByPath[path]
	if !ok {
		return path
	}
	best, size := path, 1<<30
	for _, id := range p.Ix.SymbolsOf(fi) {
		if s := p.Ix.Syms[id]; s.Line <= line && line <= s.End && s.End-s.Line < size {
			best, size = p.Ix.ID(id), s.End-s.Line
		}
	}
	return best
}

func (p *Project) score(it *ReviewItem, ids map[string]int, added []gitx.Line, own map[string]bool, cov *Coverage) {
	why := func(points int, format string, a ...any) {
		it.Score += points
		it.Why = append(it.Why, fmt.Sprintf(format, a...))
	}
	seen := map[string]bool{}
	for _, f := range it.Findings {
		w := weight[f.Kind]
		if f.Level == "info" {
			w /= 4
		} else if f.Level == "error" {
			w = max(w, 35)
		}
		if seen[f.Kind] {
			w /= 3
		}
		seen[f.Kind] = true
		it.Score += w
	}
	for _, t := range topics {
		if t.re.MatchString(it.ID) && !lang.IsTest(it.Path) && lang.Detect(it.Path) != "text" {
			why(t.score, "deals with %s", t.name)
			break
		}
	}
	id, known := ids[it.ID]
	if !known {
		return
	}
	s := p.Ix.Syms[id]
	lines := 0
	for _, l := range added {
		if l.N >= s.Line && l.N <= s.End {
			lines++
		}
	}
	switch {
	case lines > 60:
		why(10, "%d new lines", lines)
	case lines > 20:
		why(5, "%d new lines", lines)
	}
	callers := p.Callers([]int{id}, 1)
	for _, c := range callers {
		if !c.Test {
			it.UsedBy++
		}
	}
	switch {
	case it.Change == string(Added):
	case it.UsedBy >= 20:
		why(15, "used in %d places", it.UsedBy)
	case it.UsedBy >= 5:
		why(8, "used in %d places", it.UsedBy)
	}
	if s.Kind == "func" || s.Kind == "method" {
		it.Tests = p.testedBy(id)
		if len(it.Tests) == 0 && s.End-s.Line >= 2 && p.hasTests() {
			why(8, "no test seems to reach it")
		}
		if u := cov.uncovered(it.Path, s.Line, s.End, added); u != "" {
			it.Uncovered = u
			why(8, "tests never run some of its new lines")
		}
	}
	fixes := 0
	for _, f := range p.Ix.Hist.Fixes[it.Path] {
		if !own[f] {
			fixes++
		}
	}
	if fixes >= 4 && it.Score > 0 {
		why(5, "its file needed %d recent bug fixes", fixes)
	}
}

// questions asks about the lines that were added, and about the whole of a
// function that lost a check, because the rest of it may have relied on it.
func (p *Project) questions(path string, d *Delta, items map[string]*ReviewItem, added []gitx.Line) map[string][]string {
	src, ok := d.New[path]
	if !ok {
		return map[string][]string{}
	}
	var open [][2]int
	if fi, ok := p.Ix.ByPath[path]; ok {
		for _, id := range p.Ix.SymbolsOf(fi) {
			it := items[p.Ix.ID(id)]
			if it == nil {
				continue
			}
			for _, f := range it.Findings {
				if f.Kind == "guard" || f.Kind == "access" || f.Kind == "errors" {
					open = append(open, [2]int{p.Ix.Syms[id].Line, p.Ix.Syms[id].End})
					break
				}
			}
		}
	}
	out := map[string][]string{}
	for _, q := range lang.Questions(path, src, func(n int) bool {
		for _, r := range open {
			if n >= r[0] && n <= r[1] {
				return true
			}
		}
		return isAdded(added, n)
	}) {
		out[q.Sym] = append(out[q.Sym], HideSecrets(fmt.Sprintf("L%d %s", q.Line, q.Text)))
	}
	return out
}

// sum ranks the items and rates the whole change.
func (p *Project) sum(rv *Review, items map[string]*ReviewItem) {
	var all []*ReviewItem
	for _, it := range items {
		all = append(all, it)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].ID < all[j].ID
	})
	total, floor := 0, 0
	for i, it := range all {
		if i == 0 {
			total += it.Score
		} else if i < 8 {
			total += it.Score / 5
		}
		loud := false
		for _, f := range it.Findings {
			loud = loud || f.Level != "info"
			switch {
			case f.Kind == "secret" && f.Level == "error":
				floor = max(floor, 60)
			case f.Kind == "access" || f.Level == "error":
				floor = max(floor, 35)
			}
		}
		if it.Score >= 8 || loud || len(it.Questions) > 0 {
			rv.Items = append(rv.Items, *it)
		} else {
			rv.Quiet = append(rv.Quiet, it.ID)
		}
	}
	for _, f := range rv.General {
		if f.Kind == "rules-edited" || f.Level == "error" {
			floor = max(floor, 35)
		}
		if f.Kind == "rules-edited" {
			rv.Why = append(rv.Why, "it edits the project's own rules")
		}
	}
	if rv.Added > 1000 {
		total += 15
		rv.Why = append(rv.Why, fmt.Sprintf("%d new lines are a lot for one review", rv.Added))
	} else if rv.Added > 400 {
		total += 8
	}
	for _, it := range all[:min(3, len(all))] {
		what := ""
		for _, f := range it.Findings {
			if f.Level != "info" {
				what = kindName[f.Kind]
				break
			}
		}
		if what == "" && len(it.Why) > 0 {
			what = it.Why[0]
		}
		if what != "" && it.Score >= 15 {
			rv.Why = append(rv.Why, code(it.ID)+": "+what)
		}
	}
	switch total = max(total, floor); {
	case total >= 60:
		rv.Risk, rv.Reviewers = "critical", 3
	case total >= 35:
		rv.Risk, rv.Reviewers = "high", 3
	case total >= 15:
		rv.Risk, rv.Reviewers = "medium", 2
	default:
		rv.Risk, rv.Reviewers = "low", 1
	}
}

var kindName = map[string]string{"secret": "may hold a secret", "access": "an access check changed", "rule": "breaks a project rule", "errors": "handles errors differently",
	"guard": "an early exit went away", "await": "something is no longer awaited", "missed": "other code was not updated", "callers": "callers were not updated",
	"logic": "a condition was turned around", "boundary": "a limit moved", "cleanup": "a cleanup went away", "leftover": "something was left behind", "test": "tests cover less",
	"copy": "repeats existing code", "require": "a file that should change too did not", "env": "needs a new setting", "name": "a file name is made to deceive", "stale-note": "a note may be untrue now", "partner": "usually changes with another file"}

// Text renders a review for a terminal or an agent. max limits the items.
func (rv *Review) Text(max int) string {
	var b strings.Builder
	rv.head(&b, func(s string) string { return s })
	for i, it := range rv.Items {
		if i == max {
			fmt.Fprintf(&b, "\n%d more with a lower score. Use --max to see them.\n", len(rv.Items)-max)
			break
		}
		fmt.Fprintf(&b, "\n%d. %s", i+1, it.ID)
		if it.Line > 0 {
			fmt.Fprintf(&b, "  L%d", it.Line)
		}
		fmt.Fprintf(&b, "  (%s)\n", it.Change)
		if len(it.Why) > 0 {
			fmt.Fprintf(&b, "   %s\n", strings.Join(it.Why, "; "))
		}
		for _, f := range it.Findings {
			mark := "!"
			if f.Level == "info" {
				mark = "-"
			}
			at := ""
			if f.Line > 0 && f.Line != it.Line {
				at = fmt.Sprintf("L%d ", f.Line)
			}
			fmt.Fprintf(&b, "   %s %s%s\n", mark, at, it.trim(f.Text))
		}
		for _, q := range it.Questions {
			fmt.Fprintf(&b, "   ? %s\n", q)
		}
		if it.Uncovered != "" {
			fmt.Fprintf(&b, "   not run by any test: %s\n", it.Uncovered)
		}
		if len(it.Tests) > 0 {
			fmt.Fprintf(&b, "   tests: %s\n", some(it.Tests, 3))
		}
	}
	for _, f := range rv.General {
		fmt.Fprintf(&b, "\n%s\n", f)
	}
	if len(rv.Notes) > 0 {
		fmt.Fprintf(&b, "\nProject notes about this code: %s\n", some(rv.Notes, 6))
	}
	if len(rv.Quiet) > 0 {
		fmt.Fprintf(&b, "\nAlso changed, nothing stands out: %s\n", some(rv.Quiet, 10))
	}
	b.WriteString("\nThese are leads to check, not proof of bugs. moor cannot tell what the change was meant to do.\n")
	return b.String()
}

// trim drops the symbol's name from the front of a finding about it.
func (it *ReviewItem) trim(s string) string {
	if _, sym, ok := strings.Cut(it.ID, "#"); ok {
		return strings.TrimPrefix(s, sym+": ")
	}
	return s
}

func (rv *Review) head(b *strings.Builder, esc func(string) string) {
	what := "the working tree"
	if rv.Head != "" {
		what = fmt.Sprintf("%.9s", rv.Head)
	}
	fmt.Fprintf(b, "Review of %s since %.9s: %d changed definitions in %d files, %d new lines.\n", what, rv.Base, rv.Functions, rv.Files, rv.Added)
	fmt.Fprintf(b, "Risk: %s.", rv.Risk)
	if len(rv.Why) > 0 {
		fmt.Fprintf(b, " %s.", esc(strings.Join(rv.Why, "; ")))
	}
	b.WriteString("\n")
	switch {
	case rv.Risk == "critical":
		b.WriteString("Worth 3 independent reviews, and a person who knows this code.\n")
	case rv.Reviewers > 1:
		fmt.Fprintf(b, "Worth %d independent reviews.\n", rv.Reviewers)
	}
}

// Marker finds moorline's own comment on a pull request again.
const Marker = "<!-- moorline-review -->"

// Markdown renders a review as a pull request comment.
func (rv *Review) Markdown(max int) string {
	var b strings.Builder
	// The second line carries the rating for scripts. Nothing from the
	// pull request comes before it, and escaped text cannot start a comment.
	b.WriteString(Marker + "\n<!-- risk: " + rv.Risk + " -->\n### moorline review\n\n")
	rv.head(&b, escape)
	if len(rv.Items) > 0 {
		b.WriteString("\n")
	}
	for i, it := range rv.Items {
		if i == max || b.Len() > 50000 { // GitHub allows 65536 characters
			fmt.Fprintf(&b, "\n%d more with a lower score. Run `moor review` to see them.\n", len(rv.Items)-i)
			break
		}
		fmt.Fprintf(&b, "%d. **%s** (%s)", i+1, code(it.ID), it.Change)
		if len(it.Why) > 0 {
			b.WriteString(": " + escape(strings.Join(it.Why, "; ")))
		}
		b.WriteString("\n")
		for _, f := range it.Findings {
			mark := "⚠️ "
			if f.Level == "error" {
				mark = "⛔ "
			} else if f.Level == "info" {
				mark = ""
			}
			at := ""
			if f.Line > 0 {
				at = fmt.Sprintf("line %d: ", f.Line)
			}
			fmt.Fprintf(&b, "   - %s%s%s\n", mark, at, escape(it.trim(f.Text)))
		}
		for _, q := range it.Questions {
			fmt.Fprintf(&b, "   - ❓ %s\n", escape(q))
		}
		if it.Uncovered != "" {
			fmt.Fprintf(&b, "   - Not run by any test: %s\n", it.Uncovered)
		}
	}
	for _, f := range rv.General {
		fmt.Fprintf(&b, "\n%s\n", escape(f.Text))
	}
	if len(rv.Quiet) > 0 {
		fmt.Fprintf(&b, "\n<details><summary>%d more changes where nothing stands out</summary>\n\n", len(rv.Quiet))
		for i, q := range rv.Quiet {
			if i == 40 {
				fmt.Fprintf(&b, "- and %d more\n", len(rv.Quiet)-40)
				break
			}
			fmt.Fprintf(&b, "- %s\n", code(q))
		}
		b.WriteString("\n</details>\n")
	}
	b.WriteString("\nThese are leads to check, not proof of bugs. moorline cannot tell what the change was meant to do. A `moor:ignore` comment silences a warning on its line; errors, secrets and project rules cannot be silenced.\n")
	return b.String()
}

// code quotes text, such as a file name from a pull request, as inline
// code. A line break would end the code span, so there is none.
func code(s string) string { return "`" + flat.Replace(strings.ReplaceAll(s, "`", "'")) + "`" }

var flat = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// autolinkRE finds what GitHub turns into a link even without brackets.
var autolinkRE = regexp.MustCompile(`(?i)\b(https?|ftp|www)([:.])`)

var special = strings.NewReplacer("\\", "\\\\", "<", "&lt;", ">", "&gt;", "&", "&amp;", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "@", "@​", "#", "\\#", "|", "\\|", "~", "\\~", "!", "\\!", "\n", " ", "\r", " ")

// escape makes text from a pull request safe to repeat in a comment: no
// links, no HTML and no mentions. Code between backticks stays as it is.
func escape(s string) string {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 { // a stray backtick: trust none of them
		return inert(strings.ReplaceAll(s, "`", "'"))
	}
	for i := range parts {
		if i%2 == 0 {
			parts[i] = inert(parts[i])
		} else {
			parts[i] = "`" + flat.Replace(parts[i]) + "`"
		}
	}
	return strings.Join(parts, "")
}

// inert escapes text outside code, and puts an invisible space into
// anything GitHub would turn into a link by itself.
func inert(s string) string {
	return autolinkRE.ReplaceAllString(special.Replace(s), "$1\u200b$2")
}

// Target says what to review. The zero value is the current branch with the
// changes that are not committed yet.
type Target struct {
	Rev      string // a branch or commit
	PR       int    // a pull request number at origin
	Base     string // compare with this instead of the main branch
	Coverage string // a coverage report; "" looks for one
}

// Reviewed opens what t names and reviews it, without changing any file in
// the working tree.
func Reviewed(dir string, t Target) (*Project, *Review, error) {
	r, err := gitx.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	head := ""
	switch {
	case t.PR < 0:
		return nil, nil, fmt.Errorf("%d is not a pull request number", t.PR)
	case t.PR > 0 && t.Rev != "":
		return nil, nil, fmt.Errorf("give a pull request or a revision, not both")
	case t.PR > 0:
		var prBase string
		head, prBase, err = r.PullRequest(t.PR)
		if t.Base == "" {
			t.Base = prBase
		}
	case t.Rev != "":
		head, err = r.Commit(t.Rev)
	}
	if err != nil {
		return nil, nil, err
	}
	var p *Project
	from := "HEAD"
	if head == "" {
		p, err = Open(dir)
	} else {
		from = head
		p, err = OpenCommit(dir, head, index.NewParseCache())
	}
	if err != nil {
		return nil, nil, err
	}
	base, err := BaseOf(r, t.Base, from)
	if err != nil {
		return nil, nil, err
	}
	if base == head { // it is already in the main branch
		if t.PR > 0 {
			return nil, nil, fmt.Errorf("pull request %d is already merged here: name the commit before it with --base", t.PR)
		}
		if base, err = r.Commit(head + "^"); err != nil {
			return nil, nil, fmt.Errorf("%s has no commit before it to compare with", t.Rev)
		}
	}
	var cov *Coverage
	if t.Coverage == "" && head == "" {
		if changed, err := r.Changed(base, ""); err == nil {
			t.Coverage = FindCoverage(r.Root, changed)
		}
		if rel, err := filepath.Rel(r.Root, t.Coverage); t.Coverage != "" && err == nil {
			if _, err := r.Run("ls-files", "--error-unmatch", "--", filepath.ToSlash(rel)); err == nil {
				t.Coverage = "" // a report in the repository is not one this run made
			}
		}
		if t.Coverage != "" {
			cov, _ = ReadCoverage(t.Coverage) // found, not asked for: skip it if it is broken
		}
	} else if t.Coverage != "" {
		if cov, err = ReadCoverage(t.Coverage); err != nil {
			return nil, nil, err
		}
	}
	rv, err := p.Review(base, cov)
	return p, rv, err
}
