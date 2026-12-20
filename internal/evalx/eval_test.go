package evalx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
)

// The index for a commit must come from its parent: code and history that
// arrived with the commit, or after it, would give the answer away.
func TestNoLookingAhead(t *testing.T) {
	dir := t.TempDir()
	git := func(a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	commit := func(msg, file, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-q", "-m", msg)
	}
	git("init", "-q", "-b", "main")
	commit("start", "a.py", "def alpha(): pass\n")
	commit("second file here", "b.py", "def beta(): pass\n")
	commit("Handle zebra quokka walrus", "b.py", "def zebra_quokka_walrus(): pass\n")

	r, err := gitx.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	log, err := r.Log("HEAD", 1)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.At(r, log[0].Parent, index.NewParseCache())
	if err != nil {
		t.Fatal(err)
	}
	if hits := ix.Search("Handle zebra quokka walrus", 2, 10); len(hits) > 0 {
		t.Errorf("found %v, which only exists after the commit", hits)
	}
	res, err := Run(r, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commits != 1 || res.Scores[3].Misses != 1 {
		t.Errorf("want one commit, missed: %+v", res)
	}
}

// Both measures must work on a real repository, and the planted mistakes must
// not be ones the code already makes.
func TestChecksAndMistakes(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	src := "package a\n\nfunc F(x []int) int {\n\tif len(x) == 0 {\n\t\treturn 0\n\t}\n\tif x[0] >= 3 {\n\t\treturn 1\n\t}\n\treturn x[0]\n}\n"
	put := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", "-A")
		run("commit", "-q", "-m", "change it")
	}
	run("init", "-q", "-b", "main")
	put("package a\n")
	put(src)
	put(strings.Replace(src, "\tif len(x) == 0 {\n\t\treturn 0\n\t}\n", "", 1))
	put(src)
	r, err := gitx.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	n, err := Checks(r, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n.Commits != 3 || n.Quiet != 2 || len(n.Kinds) != 1 || n.Kinds[0].Name != "guard" {
		t.Errorf("%+v", n)
	}
	ms, err := Mistakes(r, 10)
	if err != nil {
		t.Fatal(err)
	}
	seen, planted := 0, 0
	for _, m := range ms {
		seen, planted = seen+m.Seen, planted+m.Planted
	}
	if planted != 4 || seen != 4 { // two early exits, one >=, one ==
		t.Errorf("%d of %d: %+v", seen, planted, ms)
	}
}

// Planters see every kind of file, including ones that end mid-block.
func TestPlantersAtTheEndOfAFile(t *testing.T) {
	for _, l := range [][]string{
		{"func f() error {", "\tif err != nil {", "\t\treturn err"},
		{"if x {", "return"}, {"if (a) {"}, {"try:"}, {"}"}, {""},
	} {
		for _, pl := range planters {
			for i := range l {
				func() {
					defer func() {
						if e := recover(); e != nil {
							t.Errorf("%s on %q at %d: %v", pl.name, l, i, e)
						}
					}()
					pl.plant(l, i)
				}()
			}
		}
	}
}
