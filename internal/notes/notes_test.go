package notes

import (
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	in := "---\ntype: rule\ntitle: Money: whole cents\nanchor: a dir/x.ts#F sig=1 body=2\nanchor: b.ts\nscope: src/**\nterms: refund, pay\non: bugfix\nforbid: float\\s+x: \nrequire: LOG.md\nseverity: error\nowner: sam\n---\n\nBody --- here.\n"
	n, err := Parse("n", in)
	if err != nil {
		t.Fatal(err)
	}
	if n.Anchors[0] != (Anchor{"a dir/x.ts#F", "1", "2"}) || n.Title != "Money: whole cents" || len(n.Terms) != 2 {
		t.Errorf("%+v", n)
	}
	again, err := Parse("n", n.String())
	if err != nil || again.String() != n.String() {
		t.Errorf("not stable: %v\n%s", err, n)
	}
	if !strings.Contains(n.String(), "owner: sam") {
		t.Error("lost a header moorline does not know")
	}
	crlf, err := Parse("n", strings.ReplaceAll(in, "\n", "\r\n"))
	if err != nil || crlf.String() != n.String() {
		t.Errorf("CRLF: %v", err)
	}
}

func TestBadNotes(t *testing.T) {
	for name, in := range map[string]string{
		"no header": "hello", "open header": "---\ntitle: x\n", "no title": "---\ntype: rule\n---\n",
		"bad type": "---\ntype: x\ntitle: t\n---\n", "bad pattern": "---\ntitle: t\nforbid: (\n---\n",
		"not a pair": "---\ntitle: t\nnonsense\n---\n", "require alone": "---\ntitle: t\nrequire: a\n---\n",
	} {
		if _, err := Parse("n", in); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := Parse("../x", "---\ntitle: t\n---\n"); err == nil {
		t.Error("an id must not leave the folder")
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		g, p string
		want bool
	}{
		{"src", "src/a/b.ts", true}, {"src/", "src/b.ts", true}, {"src", "src2/b.ts", false},
		{"src/*.ts", "src/a.ts", true}, {"src/*.ts", "src/a/b.ts", false},
		{"src/**/*.ts", "src/a.ts", true}, {"src/**/*.ts", "src/a/b/c.ts", true}, {"**/*.go", "a.go", true},
		{"*.{ts,tsx}", "a.tsx", true}, {"a+b.ts", "a+b.ts", true}, {"a.ts", "axts", false}, {"é/*.ts", "é/a.ts", true},
	}
	for _, c := range cases {
		if got := Glob(c.g, c.p); got != c.want {
			t.Errorf("Glob(%q, %q) = %v", c.g, c.p, got)
		}
	}
}

func TestLessonFieldsSurviveSaving(t *testing.T) {
	in := "---\ntype: dismissed\ntitle: Never empty\nanchor: a.ts#f sig=1 body=2\nsource: review of 1a2b3c4d5\nfinding: guard\nstatus: draft\n---\n\nThe caller checks.\n"
	n, err := Parse("never-empty", in)
	if err != nil || n.String() != in || !n.Draft || n.Finding != "guard" {
		t.Fatalf("%v\n%s", err, n)
	}
	for name, text := range map[string]string{
		"dismissed without a reason":  "---\ntype: dismissed\ntitle: t\nanchor: a.ts\n---\n",
		"dismissed without an anchor": "---\ntype: dismissed\ntitle: t\n---\n\nwhy\n",
		"area without a folder":       "---\ntype: area\ntitle: t\nanchor: a.ts\n---\n",
		"area that is too long":       "---\ntype: area\ntitle: t\nanchor: a/\n---\n\n" + strings.Repeat("x", MaxSummary+1) + "\n",
		"unknown status":              "---\ntitle: t\nstatus: approved\n---\n",
	} {
		if _, err := Parse("x", text); err == nil {
			t.Errorf("accepted: %s", name)
		}
	}
}
