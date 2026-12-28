// Package gitx runs the few git commands moorline needs.
package gitx

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Repo is one working tree.
type Repo struct {
	Root   string // top of the working tree
	GitDir string // this worktree's own git directory
}

// Open finds the repository that contains dir.
func Open(dir string) (*Repo, error) {
	out, err := (&Repo{Root: dir}).Run("rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return nil, fmt.Errorf("%s is not inside a git repository", dir)
	}
	l := strings.Split(strings.TrimSpace(out), "\n")
	if len(l) != 2 {
		return nil, errors.New("git did not report a working tree (is this a bare repository?)")
	}
	return &Repo{Root: filepath.FromSlash(l[0]), GitDir: filepath.FromSlash(l[1])}, nil
}

// Run executes git in the working tree and returns its output.
func (r *Repo) Run(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotePath=false", "-c", "log.showSignature=false"}, args...)...)
	cmd.Dir = r.Root
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return string(out), nil
}

// StateDir is where caches live: inside the git directory, so that nothing
// generated ever shows up in the working tree.
func (r *Repo) StateDir() string { return filepath.Join(r.GitDir, "moorline") }

func splitZ(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Files lists tracked and new files, leaving out ignored and deleted ones.
func (r *Repo) Files() ([]string, error) {
	out, err := r.Run("ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	files := splitZ(out)
	sort.Strings(files)
	uniq := files[:0]
	for i, f := range files {
		if i == 0 || f != files[i-1] {
			uniq = append(uniq, f)
		}
	}
	return uniq, nil
}

// Commit resolves a revision to a commit id. It is safe to call with
// untrusted text.
func (r *Repo) Commit(rev string) (string, error) {
	out, err := r.Run("rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("unknown revision %q", rev)
	}
	return strings.TrimSpace(out), nil
}

// Head is the current commit, or "" in a repository without commits.
func (r *Repo) Head() string {
	h, _ := r.Commit("HEAD")
	return h
}

// Branch is the current branch name, or "" when detached.
func (r *Repo) Branch() string {
	out, _ := r.Run("symbolic-ref", "--short", "-q", "HEAD")
	return strings.TrimSpace(out)
}

// DefaultBranch guesses the branch that work merges into.
func (r *Repo) DefaultBranch() string {
	if out, err := r.Run("symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	for _, b := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := r.Commit(b); err == nil {
			return b
		}
	}
	return ""
}

// MergeBase is the last commit two revisions share.
func (r *Repo) MergeBase(a, b string) (string, error) {
	out, err := r.Run("merge-base", a, b)
	return strings.TrimSpace(out), err
}

// Entry is one file in a commit's tree.
type Entry struct{ Path, Blob string }

// Tree lists every file in a commit.
func (r *Repo) Tree(commit string) ([]Entry, error) {
	out, err := r.Run("ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	var es []Entry
	for _, l := range splitZ(out) {
		meta, p, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && f[1] == "blob" && f[0] != "120000" {
			es = append(es, Entry{p, f[2]})
		}
	}
	return es, nil
}

// Blobs reads many objects with one git process. Each name is a blob id or
// "commit:path"; missing objects are left out of the result.
func (r *Repo) Blobs(names []string) (map[string][]byte, error) {
	res := map[string][]byte{}
	var ask []string
	for _, n := range names {
		if !strings.ContainsAny(n, "\n\r") {
			ask = append(ask, n)
		}
	}
	if len(ask) == 0 {
		return res, nil
	}
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = r.Root
	cmd.Stdin = strings.NewReader(strings.Join(ask, "\n") + "\n")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer cmd.Wait()
	br := bufio.NewReaderSize(out, 1<<16)
	for _, n := range ask {
		head, err := br.ReadString('\n')
		if err != nil {
			return res, fmt.Errorf("git cat-file: %w", err)
		}
		f := strings.Fields(head)
		if len(f) < 3 || f[len(f)-1] == "missing" || f[len(f)-1] == "ambiguous" {
			continue
		}
		size, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			continue
		}
		buf := make([]byte, size+1)
		if _, err := io.ReadFull(br, buf); err != nil {
			return res, err
		}
		if f[len(f)-2] == "blob" {
			res[n] = buf[:size]
		}
	}
	return res, nil
}

// Commit history, newest first.
type LogEntry struct {
	Hash, Parent, Subject string
	Files                 []string
}

// Log reads up to max non-merge commits reachable from rev.
func (r *Repo) Log(rev string, max int, extra ...string) ([]LogEntry, error) {
	args := []string{"log", "--no-merges", "--no-renames", "-z", "--name-only", "--format=%x01%H %P%x02%s%x02", "-n", strconv.Itoa(max)}
	args = append(append(args, extra...), rev, "--")
	out, err := r.Run(args...)
	if err != nil {
		return nil, err
	}
	var log []LogEntry
	for _, rec := range strings.Split(out, "\x01") {
		parts := strings.SplitN(rec, "\x02", 3)
		if len(parts) != 3 {
			continue
		}
		ids := strings.Fields(parts[0])
		if len(ids) == 0 {
			continue
		}
		e := LogEntry{Hash: ids[0], Subject: parts[1]}
		if len(ids) > 1 {
			e.Parent = ids[1]
		}
		for _, f := range splitZ(parts[2]) {
			if f = strings.TrimPrefix(f, "\n"); f != "" {
				e.Files = append(e.Files, f)
			}
		}
		log = append(log, e)
	}
	return log, nil
}

// Message is a commit's whole message.
type Message struct{ Hash, Parent, Date, Subject, Body string }

// Messages reads the messages of up to max non-merge commits, newest first.
func (r *Repo) Messages(rev string, max int) ([]Message, error) {
	out, err := r.Run("log", "--no-merges", "-z", "--format=%H%x02%P%x02%cs%x02%s%x02%b", "-n", strconv.Itoa(max), rev, "--")
	if err != nil {
		return nil, err
	}
	var ms []Message
	for _, rec := range splitZ(out) {
		if f := strings.SplitN(rec, "\x02", 5); len(f) == 5 {
			parent, _, _ := strings.Cut(f[1], " ")
			ms = append(ms, Message{f[0], parent, f[2], f[3], strings.TrimSpace(f[4])})
		}
	}
	return ms, nil
}

// DiffLine is one line of a file as a diff shows it: ' ' kept, '+' added or
// '-' removed. N is its line in the new version; for a removed line, the
// line that now stands in its place.
type DiffLine struct {
	Op   byte
	N    int
	Text string
}

// Whole returns each changed file line by line, with what was added and
// removed marked, between two commits or up to the working tree when to is
// "". Files that git treats as binary are left out.
func (r *Repo) Whole(from, to string, files []string) (map[string][]DiffLine, error) {
	res := map[string][]DiffLine{}
	if len(files) == 0 {
		return res, nil
	}
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	// The files are picked from the output: thousands of them would not fit
	// on a command line.
	out, err := r.diff(from, to, "-U1000000000")
	if err != nil {
		return nil, err
	}
	file, n, body := "", 0, false
	was := ""
	for _, l := range strings.Split(string(out), "\n") {
		if !body || strings.HasPrefix(l, "diff --git ") {
			// Inside a hunk every line starts with ' ', '+', '-' or '\\'.
			switch {
			case strings.HasPrefix(l, "diff --git "):
				file, was, body = "", "", false
			case strings.HasPrefix(l, "--- "):
				was = unquote(strings.TrimSuffix(l[4:], "\t"))
			case strings.HasPrefix(l, "+++ "):
				if file = unquote(strings.TrimSuffix(l[4:], "\t")); file == "/dev/null" {
					file = was
				}
			case strings.HasPrefix(l, "@@ "):
				n, _ = hunkStart(l)
				n, body = max(n, 1), true
			}
			continue
		}
		if l == "" || l[0] == '\\' || !want[file] {
			continue
		}
		res[file] = append(res[file], DiffLine{l[0], n, strings.TrimSuffix(l[1:], "\r")})
		if l[0] != '-' {
			n++
		}
	}
	if to != "" {
		return res, nil
	}
	more, err := r.Untracked()
	if err != nil {
		return nil, err
	}
	for _, f := range more {
		if !want[f] {
			continue
		}
		b, err := r.Read(f)
		if err != nil || !IsText(b) {
			continue
		}
		for i, t := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			res[f] = append(res[f], DiffLine{'+', i + 1, strings.TrimSuffix(t, "\r")})
		}
	}
	return res, nil
}

// diff compares two commits, or a commit and the working tree when to is "".
// What git takes for binary is compared again as text when it is text: a line
// in .gitattributes or one odd byte must not hide code from a review.
func (r *Repo) diff(from, to, context string) (string, error) {
	revs := []string{from}
	if to != "" {
		revs = append(revs, to)
	}
	args := append([]string{"-c", "diff.suppressBlankEmpty=false", "diff", context, "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-prefix"}, revs...)
	out, err := r.Run(append(args, "--")...)
	if err != nil || !strings.Contains(out, "\nBinary files ") {
		return out, err
	}
	stat, err := r.Run(append(append([]string{"diff", "--numstat", "--no-ext-diff", "--no-textconv", "--no-renames", "-z"}, revs...), "--")...)
	if err != nil {
		return "", err
	}
	var hidden []string
	for _, l := range splitZ(stat) {
		if f, ok := strings.CutPrefix(l, "-\t-\t"); ok && r.textAt(from, to, f) {
			hidden = append(hidden, f)
		}
	}
	for len(hidden) > 0 { // a few hundred at a time fit on a command line
		n := min(200, len(hidden))
		more, err := r.Run(append(append(append([]string{"--literal-pathspecs"}, args...), "--text", "--"), hidden[:n]...)...)
		if err != nil {
			return "", err
		}
		out += "\n" + more
		hidden = hidden[n:]
	}
	return out, nil
}

// textAt reports whether a changed file is text in every version it has.
func (r *Repo) textAt(from, to, f string) bool {
	if strings.ContainsAny(f, "\n\r") {
		return true // git cat-file cannot name it, so show it rather than not
	}
	names := []string{from + ":" + f}
	if to != "" {
		names = append(names, to+":"+f)
	}
	blobs, err := r.Blobs(names)
	if err != nil {
		return false
	}
	found := false
	for _, n := range names {
		if b, ok := blobs[n]; ok {
			if !IsText(b) {
				return false
			}
			found = true
		}
	}
	if to == "" {
		if b, err := r.Read(f); err == nil {
			return IsText(b)
		} else if !os.IsNotExist(err) {
			return false
		}
	}
	return found
}

// IsText tells text from binary data. A few odd bytes do not make a file
// binary, or one of them in a comment would hide the rest from a review.
func IsText(b []byte) bool {
	n := bytes.Count(b, []byte{0})
	if n == 0 {
		return true
	}
	if n*10 >= len(b) {
		return false
	}
	if utf8.Valid(b) {
		return true
	}
	plain := 0
	for _, c := range b {
		if c >= ' ' && c < 0x7f || c == '\t' || c == '\n' || c == '\r' {
			plain++
		}
	}
	return plain*10 > len(b)*8
}

// Changed lists files that differ between two commits, or between a commit
// and the working tree (new files included) when to is "".
func (r *Repo) Changed(from, to string) ([]string, error) {
	args := []string{"diff", "--name-only", "--no-renames", "-z", from}
	if to != "" {
		args = append(args, to)
	}
	out, err := r.Run(append(args, "--")...)
	if err != nil {
		return nil, err
	}
	files := splitZ(out)
	if to == "" {
		more, err := r.Untracked()
		if err != nil {
			return nil, err
		}
		files = append(files, more...)
	}
	sort.Strings(files)
	return files, nil
}

// Untracked lists new files that are not ignored.
func (r *Repo) Untracked() ([]string, error) {
	out, err := r.Run("ls-files", "-z", "--others", "--exclude-standard")
	return splitZ(out), err
}

// Line is one added line of a diff.
type Line struct {
	N    int
	Text string
}

// Added returns the lines each file gained between two commits, or between
// a commit and the working tree when to is "".
func (r *Repo) Added(from, to string) (map[string][]Line, error) {
	out, err := r.diff(from, to, "-U0")
	if err != nil {
		return nil, err
	}
	res := map[string][]Line{}
	file, n, inHunk := "", 0, 0
	for _, l := range strings.Split(out, "\n") {
		switch {
		case inHunk > 0 && strings.HasPrefix(l, "+"):
			res[file] = append(res[file], Line{n, strings.TrimSuffix(l[1:], "\r")})
			n++
			inHunk--
		case strings.HasPrefix(l, "diff --git "):
			file, inHunk = "", 0
		case inHunk == 0 && strings.HasPrefix(l, "+++ "):
			file = unquote(strings.TrimSuffix(l[4:], "\t"))
		case strings.HasPrefix(l, "@@ "):
			n, inHunk = hunkStart(l)
		}
	}
	delete(res, "/dev/null")
	if to != "" {
		return res, nil
	}
	more, err := r.Untracked()
	if err != nil {
		return nil, err
	}
	for _, f := range more {
		b, err := r.Read(f)
		if err != nil || !IsText(b) {
			continue
		}
		for i, t := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			res[f] = append(res[f], Line{i + 1, strings.TrimSuffix(t, "\r")})
		}
	}
	return res, nil
}

// PullRequest fetches a pull or merge request by number and returns its
// commit. The working tree is left alone.
//
// It also fetches origin's main branch as it is now, and returns it as base:
// a local copy may be old, and then commits that reached the main branch
// in the meantime would look like part of the pull request.
func (r *Repo) PullRequest(n int) (head, base string, err error) {
	if n <= 0 {
		return "", "", fmt.Errorf("%d is not a pull request number", n)
	}
	local := fmt.Sprintf("refs/moorline/pr/%d", n)
	for _, ref := range []string{"refs/pull/%d/head", "refs/merge-requests/%d/head"} { // GitHub, GitLab
		if _, err = r.Run("fetch", "--quiet", "--no-tags", "origin", "+"+fmt.Sprintf(ref, n)+":"+local, "+HEAD:"+local+"-base"); err == nil {
			if head, err = r.Commit(local); err != nil {
				return "", "", err
			}
			base, _ = r.Commit(local + "-base")
			return head, base, nil
		}
	}
	return "", "", fmt.Errorf("cannot fetch pull request %d from origin: %w", n, err)
}

// Mentions reports whether a file that matches the globs contains a word, in
// a commit or, when commit is "", in the working tree. When git fails it
// says yes: it is used to raise a finding, and a failure is no finding.
func (r *Repo) Mentions(commit, word string, globs ...string) bool {
	args := []string{"-c", "core.quotePath=false", "grep", "-qwF", "-e", word}
	if commit == "" {
		args = append(args, "--untracked")
	} else {
		args = append(args, commit)
	}
	cmd := exec.Command("git", append(append(args, "--"), globs...)...)
	cmd.Dir = r.Root
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	err := cmd.Run()
	var exit *exec.ExitError
	return !(errors.As(err, &exit) && exit.ExitCode() == 1) // 1 means: not found
}

// unquote reads a path that git wrote in quotes because it holds a tab, a
// line break, a quote or a backslash. Without it, the added lines of such a
// file would go unchecked.
func unquote(p string) string {
	if len(p) > 1 && p[0] == '"' {
		if u, err := strconv.Unquote(p); err == nil {
			return u
		}
	}
	return p
}

// hunkStart reads the new file's start line and length from "@@ -a,b +c,d @@".
func hunkStart(l string) (start, count int) {
	for _, f := range strings.Fields(l) {
		if strings.HasPrefix(f, "+") {
			a, b, ok := strings.Cut(f[1:], ",")
			start, _ = strconv.Atoi(a)
			count = 1
			if ok {
				count, _ = strconv.Atoi(b)
			}
			return
		}
	}
	return
}

const maxFile = 512 << 10

// Read returns a file from the working tree. It refuses links and very
// large files, so a repository cannot point moorline at files outside it.
func (r *Repo) Read(p string) ([]byte, error) {
	full := filepath.Join(r.Root, filepath.FromSlash(p))
	st, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxFile {
		return nil, fmt.Errorf("%s: skipped", p)
	}
	return os.ReadFile(full)
}

// Worktree is another checkout of the same clone.
type Worktree struct{ Path, Branch string }

// Worktrees lists every checkout of this clone.
func (r *Repo) Worktrees() []Worktree {
	out, _ := r.Run("worktree", "list", "--porcelain")
	var ws []Worktree
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			ws = append(ws, Worktree{Path: p})
		} else if b, ok := strings.CutPrefix(l, "branch refs/heads/"); ok && len(ws) > 0 {
			ws[len(ws)-1].Branch = b
		}
	}
	return ws
}

// Branches lists local and remote branches, most recently changed first.
func (r *Repo) Branches(max int) []string {
	out, _ := r.Run("for-each-ref", "--sort=-committerdate", "--count="+strconv.Itoa(max),
		"--format=%(refname:short)%09%(symref)", "refs/heads", "refs/remotes")
	var bs []string
	for _, l := range strings.Split(out, "\n") {
		name, sym, _ := strings.Cut(l, "\t")
		if name != "" && sym == "" {
			bs = append(bs, name)
		}
	}
	return bs
}
