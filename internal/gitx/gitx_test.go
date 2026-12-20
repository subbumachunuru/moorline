package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestChangesWithAwkwardNames(t *testing.T) {
	dir := t.TempDir()
	git := func(a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write("a b é.go", "one\ntwo\n")
	write("gone.go", "x\n")
	git("add", "-A")
	git("commit", "-q", "-m", "start")
	write("a b é.go", "one\n++ not a header\ntwo\nthree\n")
	write("new file.go", "n\n")
	os.Remove(filepath.Join(dir, "gone.go"))

	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	added, err := r.Added("HEAD", "")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]Line{"a b é.go": {{2, "++ not a header"}, {4, "three"}}, "new file.go": {{1, "n"}}}
	if !reflect.DeepEqual(added, want) {
		t.Errorf("got %v\nwant %v", added, want)
	}
	files, err := r.Changed("HEAD", "")
	if err != nil || len(files) != 3 {
		t.Errorf("changed: %v %v", files, err)
	}
	log, err := r.Log("HEAD", 5)
	if err != nil || len(log) != 1 || !reflect.DeepEqual(log[0].Files, []string{"a b é.go", "gone.go"}) {
		t.Errorf("log: %+v %v", log, err)
	}
	blobs, err := r.Blobs([]string{"HEAD:a b é.go", "HEAD:missing"})
	if err != nil || string(blobs["HEAD:a b é.go"]) != "one\ntwo\n" || len(blobs) != 1 {
		t.Errorf("blobs: %q %v", blobs, err)
	}
	if _, err := r.Commit("--help"); err == nil {
		t.Error("an option must not pass as a revision")
	}
}

// git quotes names with line breaks or tabs; their added lines must still be
// found, or the checks that read them would never see them.
func TestAddedReadsQuotedNames(t *testing.T) {
	dir := t.TempDir()
	git := func(a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("x\n"), 0o644)
	git("add", "-A")
	git("commit", "-q", "-m", "start")
	name := "b\n\t\"c\".go"
	os.WriteFile(filepath.Join(dir, name), []byte("one\n"), 0o644)
	git("add", "--", name)
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	added, err := r.Added("HEAD", "")
	if err != nil || !reflect.DeepEqual(added[name], []Line{{1, "one"}}) {
		t.Errorf("%q %v", added, err)
	}
	if !r.Mentions("no-such-commit", "x", "*.go") {
		t.Error("a failed search must not count as: not mentioned")
	}
	if r.Mentions("HEAD", "nowhere", "*.go") || !r.Mentions("HEAD", "x", "*.go") {
		t.Error("Mentions is wrong")
	}
}
