package evalx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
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
	ix, err := at(r, log[0].Parent, &parseCache{files: map[string]*lang.File{}})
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
