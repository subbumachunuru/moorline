package work

import (
	"fmt"
	"strings"
	"testing"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/notes"
)

func (r *repo) add(n *notes.Note) {
	r.t.Helper()
	if n.ID == "" {
		n.ID = notes.Slug(n.Title)
	}
	n.Severity = "warn"
	if err := n.Verify(r.open().Ix); err != nil {
		r.t.Fatal(err)
	}
	if err := n.Save(r.dir); err != nil {
		r.t.Fatal(err)
	}
}

// One file often holds most of what a request needs, so the list must not
// stop at a fixed number of functions for each file.
func TestContextNamesEveryFunctionThatFits(t *testing.T) {
	t.Parallel()
	src := ""
	for _, n := range []string{"Create", "Cancel", "Resend", "Settle", "Archive", "Export", "Merge"} {
		src += "export function invoice" + n + "(id: string) { return store.invoice(id) }\n"
	}
	r := newRepo(t, map[string]string{"src/invoice.ts": src, "src/menu.ts": "export function openMenu() { return 1 }\n"})
	c := r.open().Context("invoice handling", 600, nil)
	if n := strings.Count(c.Text, "function invoice"); n != 7 || len(c.Syms) != 7 {
		t.Errorf("%d of 7 named:\n%s", n, c.Text)
	}
	seen := &Seen{}
	seen.AddListed(r.open(), c.Syms)
	again := r.open().Context("invoice handling", 600, seen)
	if strings.Contains(again.Text, "function invoice") || !strings.Contains(again.Text, "Listed before, and still relevant: ") {
		t.Errorf("listed twice:\n%s", again.Text)
	}
}

func TestReadSendsCodeOnce(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	p := r.open()
	first := p.Read("average of an order", 1500, nil)
	if !strings.Contains(first.Text, "return o.total / o.items.length") {
		t.Fatalf("the code is missing:\n%s", first.Text)
	}
	seen := &Seen{}
	seen.AddCode(first)
	second := p.Read("average of an order", 1500, seen)
	if strings.Contains(second.Text, "return o.total / o.items.length") || !strings.Contains(second.Text, "src/order.ts#average L3-6") {
		t.Errorf("sent twice, or not named:\n%s", second.Text)
	}
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "o.total / o.items.length", "o.total / o.items.length / 2", 1)})
	third := r.open().Read("average of an order", 1500, seen)
	if !strings.Contains(third.Text, "o.items.length / 2") || !strings.Contains(third.Text, "changed since you last saw it") {
		t.Errorf("changed code must be sent again:\n%s", third.Text)
	}
}

func TestReadStaysInBudget(t *testing.T) {
	t.Parallel()
	long := "export function refundEverything(orders: Order[]) {\n"
	for i := 0; i < 400; i++ {
		long += fmt.Sprintf("  step%d()\n", i)
	}
	long += "  if (refunded) return early\n"
	for i := 0; i < 400; i++ {
		long += fmt.Sprintf("  more%d()\n", i)
	}
	files := orders()
	files["src/refund.ts"] = long + "}\n"
	files["src/key.ts"] = "export function refundKey() {\n  return '" + "AKIA" + "QYLPMN5HFIQR7XYZ" + "'\n}\n"
	p := newRepo(t, files).open()
	for _, budget := range []int{200, 500, 1000, 4000} {
		x := p.Read("refund orders with a key", budget, nil)
		if n := Tokens(x.Text); n > budget {
			t.Errorf("budget %d: %d tokens", budget, n)
		}
		if strings.Contains(x.Text, "QYLPMN5HFIQR7XYZ") {
			t.Error("a key was printed")
		}
	}
	x := p.Read("refund orders with a key", 4000, nil)
	for _, want := range []string{"(in part)", "left out", "if (refunded) return early", "(hidden)"} {
		if !strings.Contains(x.Text, want) {
			t.Errorf("missing %q in\n%s", want, x.Text)
		}
	}
	if len(x.Part) != 1 {
		t.Errorf("a function shown in part must not count as seen: %v", x.Part)
	}
}

func TestDismissedFindings(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	bad := strings.Replace(orderTS, "  if (o.items.length === 0) return 0\n", "", 1)
	key := "AKIA" + "QYLPMN5HFIQR7XYZ"
	r.write(map[string]string{"src/order.ts": bad, "src/key.ts": "export function key() { return '" + key + "' }\n"})
	const guard = "average: an early exit was removed"
	if got := r.check(); !strings.Contains(got, guard) {
		t.Fatal(got)
	}
	r.add(&notes.Note{Type: notes.Dismissed, Title: "Orders are never empty", Finding: "guard", Body: "The cart refuses empty orders.",
		Anchors: []notes.Anchor{{Target: "src/order.ts#average"}}})
	r.add(&notes.Note{Type: notes.Dismissed, Title: "The key is fine", Finding: "secret", Body: "Trust me.",
		Anchors: []notes.Anchor{{Target: "src/key.ts#key"}}})
	got := r.check()
	if strings.Contains(got, guard) || !strings.Contains(got, "1 finding was dismissed before") {
		t.Errorf("not dismissed, or not counted:\n%s", got)
	}
	if !strings.Contains(got, "looks like an AWS access key") {
		t.Errorf("a note silenced a leaked key:\n%s", got)
	}
	// The change that adds the note is still shown with the finding.
	rv := r.review(Target{})
	if text := rv.Text(20); !strings.Contains(text, "(this change dismisses it: Orders are never empty)") {
		t.Errorf("the author of a change cleared their own finding:\n%s", text)
	}
	// New behaviour brings the finding back.
	r.write(map[string]string{"src/order.ts": strings.Replace(bad, "o.total / o.items.length", "2 * o.total / o.items.length", 1)})
	if got := r.check(); !strings.Contains(got, guard) {
		t.Errorf("the code changed, so the dismissal no longer holds:\n%s", got)
	}
}

func TestLessonsReachReviews(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.add(&notes.Note{Type: notes.Lesson, Title: "Round money down", Source: "commit 1a2b3c4d5", Body: "Rounding up paid out too much once.",
		Anchors: []notes.Anchor{{Target: "src/order.ts#average"}}})
	r.add(&notes.Note{Type: notes.Lesson, Title: "Not approved", Draft: true, Body: "x", Anchors: []notes.Anchor{{Target: "src/order.ts#average"}}})
	r.commit("Notes", nil)
	r.git("checkout", "-q", "-b", "feature")
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "o.total / o.items.length", "Math.ceil(o.total / o.items.length)", 1)})
	p, rv, err := Reviewed(r.dir, Target{})
	if err != nil {
		t.Fatal(err)
	}
	pack, err := p.Pack(rv, PackBudget)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"review": rv.Text(10), "pack": pack} {
		if !strings.Contains(text, "Lesson from before: Round money down") {
			t.Errorf("%s has no lesson:\n%s", name, text)
		}
		if strings.Contains(text, "Not approved") {
			t.Errorf("%s uses a draft:\n%s", name, text)
		}
	}
	for _, want := range []string{"-  return o.total / o.items.length", "+  return Math.ceil(o.total / o.items.length)", "called from:\n  src/page.ts#show L2:", "Rounding up paid out too much once"} {
		if !strings.Contains(pack, want) {
			t.Errorf("missing %q in\n%s", want, pack)
		}
	}
}

// missing lists changed lines that a pack neither shows nor says it left out.
func missing(p *Project, rv *Review, pack string) []string {
	files, _ := p.Repo.Changed(rv.Base, rv.Head)
	whole, err := p.Repo.Whole(rv.Base, rv.Head, files)
	if err != nil {
		return []string{err.Error()}
	}
	have := map[string]int{}
	for _, l := range strings.Split(pack, "\n") {
		have[l]++
	}
	var out []string
	for f, ls := range whole {
		if strings.Contains(pack, "\n  "+f) || strings.Contains(pack, "not shown (binary, generated or removed content): ") && strings.Contains(pack, f) && !strings.Contains(pack, "## "+f) {
			continue // named as not included
		}
		for _, l := range ls {
			if s := string(l.Op) + l.Text; l.Op != ' ' && strings.TrimSpace(l.Text) != "" && have[HideSecrets(s)] == 0 {
				out = append(out, f+": "+s)
			}
		}
	}
	return out
}

func TestPackLosesNoChange(t *testing.T) {
	t.Parallel()
	big := "export class Big {\n  name = 'a'\n"
	for i := 0; i < 30; i++ {
		big += fmt.Sprintf("  step%d() {\n    return %d\n  }\n", i, i)
	}
	files := orders()
	files["src/big.ts"] = big + "}\nregister(Big)\n"
	files["src/old.ts"] = "export function old() {\n  return 1\n}\n"
	r := newRepo(t, files)
	r.git("checkout", "-q", "-b", "feature")
	next := strings.Replace(files["src/big.ts"], "name = 'a'", "name = 'b'\n  size = 1", 1)
	next = strings.Replace(next, "  step7() {\n    return 7\n  }\n", "", 1)
	next = strings.Replace(next, "return 20", "return 21", 1)
	next = strings.Replace(next, "register(Big)", "register(Big, true)", 1)
	r.write(map[string]string{"src/big.ts": next, "src/old.ts": "", "README.md": "Set SHOP_URL first.\n", "src/new.ts": "const a = 1\nexport function fresh() {\n  return a\n}\n",
		"src/order.ts": strings.Replace(orderTS, "o.total >= 100", "o.total > 100", 1)})
	p, rv, err := Reviewed(r.dir, Target{})
	if err != nil {
		t.Fatal(err)
	}
	pack, err := p.Pack(rv, PackBudget)
	if err != nil {
		t.Fatal(err)
	}
	if m := missing(p, rv, pack); len(m) > 0 {
		t.Errorf("not in the pack: %q\n%s", m, pack)
	}
	if strings.Contains(pack, "return 12") {
		t.Errorf("unchanged methods are in the pack:\n%s", pack)
	}
	small, err := p.Pack(rv, 250)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(small, "NOT IN THIS PACK") {
		t.Errorf("a small pack must say what it leaves out:\n%s", small)
	}
}

func TestLearn(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.commit("Fix refunds that were paid twice\n\nThe provider retries a request after a timeout, so the same refund arrived twice because nothing checked its id. Ask for the order first.\n\nSigned-off-by: a", map[string]string{"src/order.ts": strings.Replace(orderTS, ">= 100", ">= 50", 1)})
	fix := r.git("rev-parse", "HEAD")
	r.commit("Fix a label\n\nSmall.", map[string]string{"src/label.ts": "export function label() { return 1 }\n"})
	cs, err := r.open().Learn(5)
	if err != nil || len(cs) != 1 || cs[0].Hash != fix || cs[0].Kind != "fix" || fmt.Sprint(cs[0].Code) != "[src/order.ts#canRefund]" || strings.Contains(cs[0].Body, "Signed-off") {
		t.Fatalf("%+v %v", cs, err)
	}
	if text := LearnText(cs); !strings.Contains(text, "--draft --type lesson") {
		t.Error(text)
	}
	r.add(&notes.Note{Type: notes.Lesson, Title: "Refunds arrive twice", Draft: true, Source: "commit " + fix[:9], Body: "x"})
	if cs, _ := r.open().Learn(5); len(cs) != 0 {
		t.Errorf("offered again although a note came from it: %+v", cs)
	}
	if err := notes.Remove(r.dir, "refunds-arrive-twice"); err != nil {
		t.Fatal(err)
	}
	if err := r.open().Skip([]string{fix[:9]}); err != nil {
		t.Fatal(err)
	}
	if cs, _ := r.open().Learn(5); len(cs) != 0 {
		t.Errorf("offered again although it was skipped: %+v", cs)
	}
	if err := r.open().Skip([]string{"--help"}); err == nil {
		t.Error("an option is not a commit")
	}
}

func TestAreas(t *testing.T) {
	t.Parallel()
	files := map[string]string{"main.go": "package main\n\nfunc main() { shop.Open() }\n", "go.mod": "module x\n"}
	for _, n := range []string{"a", "b", "c"} {
		files["shop/"+n+".go"] = "package shop\n\nfunc " + strings.ToUpper(n) + "() int { return help" + n + "() }\n\nfunc help" + n + "() int { return 1 }\n"
	}
	files["shop/tiny/t.go"] = "package tiny\n\nfunc T() {}\n"
	r := newRepo(t, files)
	p := r.open()
	if as := p.AreaList(); len(as) != 2 || as[0].Path != "shop" || as[0].Files != 4 || as[0].State != "missing" || as[1].Path != "." {
		t.Fatalf("%+v", as)
	}
	r.add(r.open().AreaNote("shop", "Sells things. The rest is detail."))
	state := func() string {
		t.Helper()
		a, err := r.open().AreaPage("shop/a.go")
		if err != nil {
			t.Fatal(err)
		}
		return a.State
	}
	if s := state(); s != "fresh" {
		t.Error(s)
	}
	if c := r.open().Context("help in shop", 800, nil); !strings.Contains(c.Text, "Area shop: Sells things. (more: moor area shop)") {
		t.Error(c.Text)
	}
	r.write(map[string]string{"shop/a.go": "package shop\n\nfunc A() int { return helpa() + 2 }\n\nfunc helpa() int { return extra() }\n\nfunc extra() int { return 3 }\n"})
	if s := state(); s != "fresh" {
		t.Errorf("a change inside an area made its summary %s", s)
	}
	r.write(map[string]string{"shop/a.go": "package shop\n\nfunc A() int { return 1 }\n\nfunc Refund() {}\n"})
	if s := state(); s != "stale" {
		t.Errorf("a new public name left the summary %s", s)
	}
	if _, err := r.open().AreaPage("nowhere"); err == nil {
		t.Error("an unknown area must be an error")
	}
}

func TestWholeDiff(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a b.go": "one\ntwo\nthree\n", "gone.go": "x\n"})
	r.write(map[string]string{"a b.go": "one\n-- two\n+++ b\nthree\n", "gone.go": "", "new.go": "n\n"})
	g, err := gitx.Open(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.Whole("HEAD", "", []string{"a b.go", "gone.go", "new.go"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]gitx.DiffLine{
		"a b.go":  {{Op: ' ', N: 1, Text: "one"}, {Op: '-', N: 2, Text: "two"}, {Op: '+', N: 2, Text: "-- two"}, {Op: '+', N: 3, Text: "+++ b"}, {Op: ' ', N: 4, Text: "three"}},
		"gone.go": {{Op: '-', N: 1, Text: "x"}},
		"new.go":  {{Op: '+', N: 1, Text: "n"}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// A field that moved into an embedded or extended type is still there.
func TestInheritedFieldsAreNotGone(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"go.mod": "module x\n", "s.go": "package x\n\ntype S struct {\n\tName string\n\tSize int\n}\n\nfunc F(s S) string { return s.Name }\n",
		"o.ts": "export interface O { total: number; id: string }\nexport function f(o: O) { return o.total }\n"})
	r.write(map[string]string{"s.go": "package x\n\ntype Base struct {\n\tName string\n}\n\ntype S struct {\n\tBase\n\tSize int\n}\n\nfunc F(s S) string { return s.Name }\n",
		"o.ts": "export interface Money { total: number }\nexport interface O extends Money { id: string }\nexport function f(o: O) { return o.total }\n"})
	if got := r.check(); strings.Contains(got, "no longer has") {
		t.Error(got)
	}
	r.write(map[string]string{"s.go": "package x\n\ntype Base struct {\n\tName string\n}\n\ntype S struct {\n\tB Base\n\tSize int\n}\n\nfunc F(s S) string { return s.Name }\n"})
	if got := r.check(); !strings.Contains(got, "S no longer has Name") {
		t.Errorf("a named field does not lend its members:\n%s", got)
	}
}

func TestEveryFileHasAnArea(t *testing.T) {
	t.Parallel()
	p := newRepo(t, map[string]string{"main.py": "x = 1\n", "lib/a.py": "y = 1\n", "lib/deep/er/b.py": "z = 1\n", "zoo/c.py": "w = 1\n"}).open()
	for i, f := range p.Ix.Files {
		if d := p.Ix.AreaOf(i); d != "." {
			t.Errorf("%s: %q", f.Path, d)
		}
	}
}
