package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (r *repo) review(t Target) *Review {
	r.t.Helper()
	_, rv, err := Reviewed(r.dir, t)
	if err != nil {
		r.t.Fatal(err)
	}
	return rv
}

func find(rv *Review, id string) *ReviewItem {
	for i := range rv.Items {
		if rv.Items[i].ID == id {
			return &rv.Items[i]
		}
	}
	return nil
}

func TestReviewRanksByRisk(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, a, b, risk string
	}{
		{"a comment", "export function average", "// The mean.\nexport function average", "low"},
		{"how the mean is worked out", "return o.total / o.items.length", "return (1 * o.total) / o.items.length", "low"},
		{"a limit on refunds", ">= 100", ">= 200", "medium"}, // it is about money
		{"an empty-list check", "  if (o.items.length === 0) return 0\n", "", "medium"},
		{"a permission check", "  if (user.role !== 'admin') return false\n", "", "critical"},
	}
	for _, c := range cases {
		r := newRepo(t, orders())
		r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, c.a, c.b, 1)})
		if rv := r.review(Target{}); rv.Risk != c.risk {
			t.Errorf("%s: %s, want %s\n%s", c.name, rv.Risk, c.risk, rv.Text(10))
		}
	}
	r := newRepo(t, orders())
	r.write(map[string]string{"src/key.ts": "export const key = 'AKIA" + "QYLPMN5HFIQR7XYZ'\n"})
	if rv := r.review(Target{}); rv.Risk != "critical" || rv.Reviewers != 3 {
		t.Errorf("a leaked key: %s", rv.Risk)
	}
}

// Losing the check for an empty list must bring up the division it protected,
// though that line did not change.
func TestReviewAsksAboutWhatACheckProtected(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "  if (o.items.length === 0) return 0\n", "", 1)})
	rv := r.review(Target{})
	it := find(rv, "src/order.ts#average")
	if it == nil || !strings.Contains(strings.Join(it.Questions, "\n"), "Divides by `o.items.length`") {
		t.Fatal(rv.Text(10))
	}
	if it.UsedBy != 1 || len(it.Tests) != 1 {
		t.Errorf("used by %d, tests %v", it.UsedBy, it.Tests)
	}
}

func TestReviewOfOtherVersions(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.git("checkout", "-q", "-b", "feature")
	bad := strings.Replace(orderTS, "  if (user.role !== 'admin') return false\n", "", 1)
	r.commit("Let more people refund", map[string]string{"src/order.ts": bad})
	head := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "main")
	r.write(map[string]string{"src/page.ts": "half-done work\n"}) // must not matter

	// A server that holds the same commit as pull request 7.
	origin := filepath.Join(t.TempDir(), "origin.git")
	r.git("clone", "-q", "--bare", r.dir, origin)
	r.git("--git-dir", origin, "update-ref", "refs/pull/7/head", head)
	r.git("--git-dir", origin, "update-ref", "-d", "refs/heads/feature")
	r.git("remote", "add", "origin", origin)

	for name, target := range map[string]Target{"branch": {Rev: "feature"}, "commit": {Rev: head}, "pull request": {PR: 7}} {
		rv := r.review(target)
		it := find(rv, "src/order.ts#canRefund")
		if it == nil || len(it.Findings) == 0 || it.Findings[0].Kind != "access" {
			t.Errorf("%s:\n%s", name, rv.Text(10))
		}
		if rv.Files != 1 {
			t.Errorf("%s: %d files, want only what it changed", name, rv.Files)
		}
	}
	if got := r.git("status", "--porcelain"); got != "M src/page.ts" {
		t.Errorf("the working tree changed: %q", got)
	}
	if got := r.git("branch", "--show-current"); got != "main" {
		t.Errorf("on branch %s", got)
	}
	if _, _, err := Reviewed(r.dir, Target{PR: 8}); err == nil {
		t.Error("a pull request that is not there must be an error")
	}
	if _, _, err := Reviewed(r.dir, Target{Rev: "--upload-pack=x"}); err == nil {
		t.Error("an option must not pass for a revision")
	}
}

// What a pull request says must not become links, mentions or HTML in the
// comment about it.
func TestMarkdownIsInert(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"if x == `a` then <img src=x> @team":   "if x == `a` then &lt;img src=x&gt; @\u200bteam",
		"stray ` tick [a](http://b)":           "stray ' tick \\[a\\](http\u200b://b)",
		"see www.evil.example or https://x.io": "see www\u200b.evil.example or https\u200b://x.io",
		"two `one` `<b>`":                      "two `one` `<b>`",
	} {
		if got := escape(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	r := newRepo(t, orders())
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "  if (user.role !== 'admin') return false\n", "  if (user.role !== '@everyone <b>`') return false\n", 1)})
	md := r.review(Target{}).Markdown(10)
	if !strings.HasPrefix(md, Marker) || strings.Contains(md, " @everyone") {
		t.Error(md)
	}
}

func TestDelicateFiles(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	r.write(map[string]string{"db/migrations/002_drop.sql": "ALTER TABLE orders DROP COLUMN total;\n", ".github/workflows/x.yml": "on: push\n"})
	text := r.review(Target{}).Text(10)
	for _, want := range []string{"db/migrations/002_drop.sql", "can it be undone", "Which secrets can this reach"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
}

func TestCoverageReports(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, src := range map[string]string{
		"lcov":      "TN:\nSF:/home/ci/shop/src/order.ts\nDA:3,1\nDA:4,0\nDA:5,0\nDA:7,2\nend_of_record\n",
		"go":        "mode: set\ngithub.com/a/shop/src/order.ts:3.10,3.20 1 1\ngithub.com/a/shop/src/order.ts:4.2,5.9 2 0\n",
		"cobertura": `<?xml version="1.0"?><coverage><packages><package name="src"><classes><class filename="src/order.ts"><lines><line number="3" hits="1"/><line number="4" hits="0"/><line number="5" hits="0"/></lines></class></classes></package></packages></coverage>`,
		"jacoco":    `<?xml version="1.0"?><report name="a"><package name="src"><sourcefile name="order.ts"><line nr="3" mi="0" ci="2"/><line nr="4" mi="3" ci="0"/><line nr="5" mi="1" ci="0"/></sourcefile></package></report>`,
	} {
		file := filepath.Join(dir, name)
		os.WriteFile(file, []byte(src), 0o644)
		r := newRepo(t, orders())
		r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "return 0\n  return o.total", "return 0 // none\n  return 1 * o.total", 1)})
		rv := r.review(Target{Coverage: file})
		if it := find(rv, "src/order.ts#average"); it == nil || it.Uncovered != "L4-5" {
			t.Errorf("%s: %+v", name, it)
		}
	}
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("hello"), 0o644)
	if _, err := ReadCoverage(bad); err == nil {
		t.Error("read nonsense as a report")
	}
	// A report from before the last edit describes other code.
	os.WriteFile(filepath.Join(dir, "coverage.out"), []byte("mode: set\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.go"), nil, 0o644)
	now := time.Now()
	os.Chtimes(filepath.Join(dir, "a.go"), now.Add(-time.Hour), now.Add(-time.Hour))
	if FindCoverage(dir, []string{"a.go"}) == "" {
		t.Error("missed a fresh report")
	}
	os.Chtimes(filepath.Join(dir, "a.go"), now.Add(time.Hour), now.Add(time.Hour))
	if FindCoverage(dir, []string{"a.go"}) != "" {
		t.Error("used an old report")
	}
}

// A local main branch that is behind origin must not pull other people's
// merged work into the review of a pull request.
func TestPullRequestUsesFreshBase(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	start := r.git("rev-parse", "HEAD")
	r.commit("Someone else's work", map[string]string{"src/page.ts": "export const page = 2\n"})
	r.git("checkout", "-q", "-b", "feature")
	r.commit("Let more people refund", map[string]string{"src/order.ts": strings.Replace(orderTS, ">= 100", "> 100", 1)})
	head := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "main")
	origin := filepath.Join(t.TempDir(), "origin.git")
	r.git("clone", "-q", "--bare", r.dir, origin)
	r.git("--git-dir", origin, "update-ref", "refs/pull/9/head", head)
	r.git("remote", "add", "origin", origin)
	r.git("reset", "-q", "--hard", start) // this copy of main is old
	rv := r.review(Target{PR: 9})
	if rv.Files != 1 {
		t.Errorf("%d files, want only what the pull request changed:\n%s", rv.Files, rv.Text(10))
	}
	if _, _, err := Reviewed(r.dir, Target{PR: -1}); err == nil {
		t.Error("-1 is no pull request")
	}
}

// Whoever writes the code also writes moor:ignore, so it must not hide what
// matters most, and what it hides is counted.
func TestIgnoreHasLimits(t *testing.T) {
	t.Parallel()
	key := "AKIA" + "QYLPMN5HFIQR7XYZ"
	r := newRepo(t, orders())
	r.write(map[string]string{
		"src/key.ts":   "// moor:ignore\nexport const key = '" + key + "'\n",
		"src/order.ts": strings.Replace(orderTS, "  if (o.items.length === 0) return 0\n", "  // moor:ignore: callers never pass an empty order\n", 1),
	})
	got := r.check()
	if !strings.Contains(got, "error src/key.ts:2: this looks like an AWS access key") {
		t.Errorf("the key was silenced:\n%s", got)
	}
	if strings.Contains(got, "early exit was removed") || !strings.Contains(got, "1 finding was silenced with moor:ignore") {
		t.Errorf("the warning was not silenced, or not counted:\n%s", got)
	}
}

// A change must not loosen the rules it is checked against.
func TestReviewUsesRulesFromBefore(t *testing.T) {
	t.Parallel()
	files := orders()
	files[".moor/notes/use-the-logger.md"] = "---\ntype: rule\ntitle: Use the logger\nscope: src/**/*.ts\nforbid: console\\.log\nseverity: error\n---\n"
	r := newRepo(t, files)
	r.git("rm", "-q", ".moor/notes/use-the-logger.md")
	r.write(map[string]string{"src/page.ts": "export const page = 1\nconsole.log(page)\n"})
	rv := r.review(Target{})
	text := rv.Text(10)
	if !strings.Contains(text, "Use the logger") || !strings.Contains(text, "edits the project's notes or rules") || rv.Risk == "low" || rv.Risk == "medium" {
		t.Errorf("risk %s:\n%s", rv.Risk, text)
	}
}

func TestSecretsStayOutOfReviews(t *testing.T) {
	t.Parallel()
	key := "sk-ant-api03-" + "Ab1CdEf2GhIjKlMnOpQrStUvWx"
	r := newRepo(t, orders())
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "user.role !== 'admin'", "user.role !== '"+key+"'", 1)})
	rv := r.review(Target{})
	js, _ := json.Marshal(rv)
	for name, out := range map[string]string{"check": r.check(), "text": rv.Text(20), "markdown": rv.Markdown(20), "json": string(js)} {
		if strings.Contains(out, "Ab1CdEf2") {
			t.Errorf("%s shows the key:\n%s", name, out)
		}
	}
}

func TestMarkdownFileNamesAndRisk(t *testing.T) {
	t.Parallel()
	r := newRepo(t, orders())
	name := "a\n\n[x](https://evil.example) @team.ts"
	r.write(map[string]string{name: "export function zz() { return 1 }\n"})
	r.git("add", "-N", "--", name)
	md := r.review(Target{}).Markdown(10)
	if strings.Contains(md, "\n[x]") || strings.Contains(md, "`a\n") {
		t.Errorf("the file name broke out of its code span:\n%s", md)
	}
	if lines := strings.SplitN(md, "\n", 3); len(lines) < 3 || lines[1] != "<!-- risk: high -->" {
		t.Errorf("the second line must carry the risk:\n%s", md)
	}
}

func TestCoverageNeedsMoreThanAFileName(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "lcov.info")
	os.WriteFile(file, []byte("SF:order.ts\nDA:3,1\nDA:4,0\nDA:5,0\nend_of_record\n"), 0o644)
	r := newRepo(t, orders())
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "return 0\n  return o.total", "return 0 // none\n  return 1 * o.total", 1)})
	if it := find(r.review(Target{Coverage: file}), "src/order.ts#average"); it != nil && it.Uncovered != "" {
		t.Errorf("a bare file name was taken for src/order.ts: %+v", it)
	}
	// A report that is committed was not made by this run.
	r.commit("Add a report", map[string]string{"coverage/lcov.info": "SF:src/order.ts\nDA:4,0\nend_of_record\n"})
	r.write(map[string]string{"src/order.ts": strings.Replace(orderTS, "return 0\n", "return -1\n", 1)})
	if it := find(r.review(Target{}), "src/order.ts#average"); it != nil && it.Uncovered != "" {
		t.Errorf("used a committed report: %+v", it)
	}
}
