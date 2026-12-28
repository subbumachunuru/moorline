package work

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/subbumachunuru/moorline/internal/notes"
)

// repo is a throwaway git repository.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T, files map[string]string) *repo {
	t.Helper()
	r := &repo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.commit("Start the shop", files)
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(files map[string]string) {
	r.t.Helper()
	for p, s := range files {
		full := filepath.Join(r.dir, p)
		if s == "" {
			os.Remove(full)
			continue
		}
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *repo) commit(msg string, files map[string]string) {
	r.write(files)
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg)
}

func (r *repo) open() *Project {
	r.t.Helper()
	p, err := Open(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *repo) check() string {
	r.t.Helper()
	p := r.open()
	base, err := Base(p.Repo, "")
	if err != nil {
		r.t.Fatal(err)
	}
	fs, err := p.Check(base, "")
	if err != nil {
		r.t.Fatal(err)
	}
	var out []string
	for _, f := range fs {
		out = append(out, f.String())
	}
	return strings.Join(out, "\n")
}

func shop() map[string]string {
	return map[string]string{
		"src/refund.ts": `import { save } from './db'
// Gives money back to a customer.
export function refund(orderId: string, cents: number) {
  return save({ orderId, cents: -cents })
}
export function unrelated() { return 1 }
`,
		"src/db.ts":          "export function save(row: object) { return row }\nexport class Repo {\n  find(id: string) { return id }\n}\n",
		"src/index.ts":       "export * from './refund'\n",
		"src/support.ts":     "import { refund } from './index'\nexport function cancelOrder(id: string) { return refund(id, 100) }\n",
		"src/refund.test.ts": "import { refund } from './refund'\ntest('refund', () => { refund('a', 1) })\n",
		"src/menu.ts":        "export const menu = ['tea', 'cake']\n",
	}
}

func TestContextFindsCodeNotesAndTests(t *testing.T) {
	t.Parallel()
	r := newRepo(t, shop())
	p := r.open()
	n := &notes.Note{ID: "cents", Type: "rule", Severity: "warn", Title: "Money is whole cents", Body: "Floats lost pennies.",
		Anchors: []notes.Anchor{{Target: "src/refund.ts#refund"}}}
	if err := n.Verify(p.Ix); err != nil {
		t.Fatal(err)
	}
	if err := n.Save(r.dir); err != nil {
		t.Fatal(err)
	}
	c := r.open().Context("refunding a customer twice", 1000, nil)
	if len(c.Files) == 0 || c.Files[0] != "src/refund.ts" {
		t.Fatalf("files: %v", c.Files)
	}
	for _, want := range []string{"Money is whole cents", "refund(orderId: string", "tests: src/refund.test.ts"} {
		if !strings.Contains(c.Text, want) {
			t.Errorf("missing %q in\n%s", want, c.Text)
		}
	}
	if strings.Contains(c.Text, "menu") {
		t.Errorf("unrelated code in\n%s", c.Text)
	}
	if c := r.open().Context("refunding a customer", 60, nil); Tokens(c.Text) > 60 {
		t.Errorf("over budget: %d tokens", Tokens(c.Text))
	}
	if c := r.open().Context("refunding a customer", 1000, &Seen{Notes: map[string]bool{"cents": true}}); strings.Contains(c.Text, "whole cents") {
		t.Error("repeated a note the session has seen")
	}
}

func TestImpactFollowsReExports(t *testing.T) {
	t.Parallel()
	im, err := newRepo(t, shop()).open().Impact([]string{"refund"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	text := im.Text()
	if !strings.Contains(text, "src/support.ts#cancelOrder") || !strings.Contains(text, "src/refund.test.ts") {
		t.Error(text)
	}
	if strings.Contains(text, "unrelated") {
		t.Error("unrelated code in impact:", text)
	}
}

func TestNoteStates(t *testing.T) {
	t.Parallel()
	src := shop()["src/refund.ts"]
	cases := []struct {
		name  string
		files map[string]string
		want  notes.State
	}{
		{"comment", map[string]string{"src/refund.ts": "// hello\n" + src}, notes.Fresh},
		{"other function", map[string]string{"src/refund.ts": strings.Replace(src, "return 1", "return 2", 1)}, notes.Fresh},
		{"body", map[string]string{"src/refund.ts": strings.Replace(src, "-cents", "cents", 1)}, notes.BodyMoved},
		{"signature", map[string]string{"src/refund.ts": strings.Replace(src, "cents: number", "cents?: number", 1)}, notes.SigChanged},
		{"moved", map[string]string{"src/refund.ts": "", "src/money/refund.ts": src}, notes.Moved},
		{"gone", map[string]string{"src/refund.ts": ""}, notes.Gone},
	}
	for _, c := range cases {
		r := newRepo(t, shop())
		n := &notes.Note{ID: "n", Type: "decision", Severity: "warn", Title: "T", Anchors: []notes.Anchor{{Target: "src/refund.ts#refund"}}}
		if err := n.Verify(r.open().Ix); err != nil {
			t.Fatal(err)
		}
		if err := n.Save(r.dir); err != nil {
			t.Fatal(err)
		}
		r.write(c.files)
		p := r.open()
		if got := p.Notes[0].State(p.Ix); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if c.want == notes.Moved {
			if err := p.Notes[0].Verify(p.Ix); err != nil || p.Notes[0].Anchors[0].Target != "src/money/refund.ts#refund" {
				t.Errorf("verify did not follow the move: %v %v", err, p.Notes[0].Anchors)
			}
		}
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	rule := "---\ntype: rule\ntitle: Use the logger\nscope: src/**/*.ts\nforbid: console\\.log\nseverity: error\n---\n"
	require := "---\ntype: rule\ntitle: Log schema changes\nscope: src/db.ts\nrequire: CHANGELOG.md\n---\n"
	long := "(rows: Row[]) {\n  const out = []\n  for (const r of rows) {\n    if (r.ok && r.total > 10) { out.push({ id: r.id, total: r.total * 2 }) }\n  }\n  return out.sort((a, b) => a.total - b.total).slice(0, 50)\n}\n"
	base := shop()
	base[".moor/notes/log.md"], base[".moor/notes/schema.md"] = rule, require
	base["src/report.ts"] = "export function topRows" + long
	base["src/old.ts"] = "export function old() { console.log('was here before') }\n"
	cases := []struct {
		name       string
		files      map[string]string
		want, omit string
	}{
		{"clean", map[string]string{"src/menu.ts": "export const menu = []\n"}, "", "e"},
		{"forbidden line", map[string]string{"src/menu.ts": "export const menu = []\nconsole.log(menu)\n"}, "error src/menu.ts:2: Use the logger", ""},
		{"forbidden line in a new file", map[string]string{"src/a/new.ts": "\nconsole.log(1)\n"}, "src/a/new.ts:2", ""},
		{"old lines are left alone", map[string]string{"src/old.ts": base["src/old.ts"] + "export const x = 1\n"}, "", "logger"},
		{"out of scope", map[string]string{"tools/a.ts": "console.log(1)\n"}, "", "logger"},
		{"missing partner", map[string]string{"src/db.ts": base["src/db.ts"] + "export const v = 2\n"}, "CHANGELOG.md was not", ""},
		{"partner present", map[string]string{"src/db.ts": base["src/db.ts"] + "export const v = 2\n", "CHANGELOG.md": "v2\n"}, "", "CHANGELOG"},
		{"missed caller", map[string]string{"src/refund.ts": strings.Replace(base["src/refund.ts"], "cents: number", "cents: Money", 1)},
			"the signature of refund changed. Not updated: src/refund.test.ts, src/support.ts#cancelOrder", ""},
		{"updated caller", map[string]string{"src/refund.ts": strings.Replace(base["src/refund.ts"], "cents: number", "cents: Money", 1),
			"src/support.ts": strings.Replace(base["src/support.ts"], "100", "usd(1)", 1), "src/refund.test.ts": "import { refund } from './refund'\nrefund('a', usd(1))\n"}, "", "Not updated"},
		{"removed", map[string]string{"src/refund.ts": "export function unrelated() { return 1 }\n"}, "refund was removed, but its name is still used by", ""},
		{"copied", map[string]string{"src/best.ts": "export function bestRows" + long}, "new bestRows is about 100% the same as src/report.ts#topRows", ""},
	}
	for _, c := range cases {
		r := newRepo(t, base)
		r.git("checkout", "-q", "-b", "work")
		r.write(c.files)
		got := r.check()
		if !strings.Contains(got, c.want) || (c.omit != "" && strings.Contains(got, c.omit)) {
			t.Errorf("%s: want %q, without %q, got:\n%s", c.name, c.want, c.omit, got)
		}
		r.git("add", "-A") // the answer must not depend on whether work is committed
		r.git("commit", "-q", "-m", "work")
		if after := r.check(); after != got {
			t.Errorf("%s: different after committing:\n%s\nbefore:\n%s", c.name, after, got)
		}
	}
}

func TestPeers(t *testing.T) {
	t.Parallel()
	base := shop()
	src := base["src/refund.ts"]
	r := newRepo(t, base)
	branch := func(name string, files map[string]string) {
		r.git("checkout", "-q", "-b", name, "main")
		r.commit(name, files)
	}
	branch("same", map[string]string{"src/refund.ts": strings.Replace(src, "-cents", "0 - cents", 1)})
	branch("contract", map[string]string{"src/db.ts": strings.Replace(base["src/db.ts"], "save(row: object)", "save(row: Row)", 1)})
	branch("elsewhere", map[string]string{"src/menu.ts": "export const menu = []\n"})
	branch("other-part", map[string]string{"src/refund.ts": strings.Replace(src, "return 1", "return 2", 1)})
	branch("mine", map[string]string{"src/refund.ts": strings.Replace(src, "-cents", "-1 * cents", 1)})
	branchCopy := strings.Replace(src, "-cents", "-1 * cents", 1)
	r.git("checkout", "-q", "-b", "stacked")
	r.commit("stacked", map[string]string{"src/refund.ts": branchCopy + "export const more = 1\n"})
	r.git("checkout", "-q", "mine")

	wt := filepath.Join(t.TempDir(), "tree")
	r.git("worktree", "add", "-q", "-b", "in-tree", wt, "main")
	if err := os.WriteFile(filepath.Join(wt, "src/refund.ts"), []byte(strings.Replace(src, "-cents", "-Math.abs(cents)", 1)), 0o644); err != nil {
		t.Fatal(err)
	}

	peers, err := r.open().Peers()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range peers {
		got[p.Name] = strings.Join(p.Links, "\n")
	}
	for name, want := range map[string]string{
		"branch same":             "SAME CODE: both change src/refund.ts#refund",
		"branch contract":         "THEY CHANGE WHAT YOU USE: src/db.ts#save",
		"branch other-part":       "same file, different parts: src/refund.ts",
		"worktree tree (in-tree)": "SAME CODE",
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("%s: want %q, got %q", name, want, got[name])
		}
	}
	if _, ok := got["branch elsewhere"]; ok {
		t.Error("reported a branch that touches nothing in common")
	}
	if strings.Contains(got["branch stacked"], "SAME CODE") {
		t.Error("a branch stacked on this one is not in conflict with it:", got["branch stacked"])
	}
}

func TestReadDoesNotFollowLinks(t *testing.T) {
	t.Parallel()
	r := newRepo(t, shop())
	secret := filepath.Join(t.TempDir(), "secret.ts")
	os.WriteFile(secret, []byte("export function topSecret() {}\n"), 0o644)
	if err := os.Symlink(secret, filepath.Join(r.dir, "src/link.ts")); err != nil {
		t.Skip("no symlinks here")
	}
	if ids := r.open().Ix.Named("topSecret"); len(ids) > 0 {
		t.Error("indexed a file outside the repository")
	}
}

func TestRepoWithoutCommits(t *testing.T) {
	t.Parallel()
	r := &repo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write(shop())
	if c := r.open().Context("refund a customer", 500, nil); len(c.Files) == 0 {
		t.Error("context must work before the first commit")
	}
}
