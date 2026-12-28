package evalx

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/subbumachunuru/moorline/internal/agent"
	"github.com/subbumachunuru/moorline/internal/gitx"
)

// The agent here is a script that solves the task only with moorline, to
// show that the two sides differ in that and in nothing else.
func TestAgentComparison(t *testing.T) {
	dir := t.TempDir()
	git := func(a ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(files map[string]string) {
		t.Helper()
		for f, s := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
			if err := os.WriteFile(filepath.Join(dir, f), []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "-A")
	}
	git("init", "-q", "-b", "main")
	// The project uses moorline already. The side without it must not.
	if _, err := agent.Install(dir, []string{"claude", "agents"}, false); err != nil {
		t.Fatal(err)
	}
	write(map[string]string{".moor/notes/total.md": "---\ntype: gotcha\ntitle: Total\nanchor: sum.py\n---\n\nx\n", "sum.py": "def total(x):\n    return 1\n", "run.sh": "grep -q 'return 2' sum.py\n"})
	git("commit", "-q", "-m", "Start")
	write(map[string]string{"sum.py": "def total(x):\n    return 2\n", "tests/test_sum.py": "x = 1\n"})
	git("commit", "-q", "-m", "Fix wrong total of orders")
	fix := git("rev-parse", "HEAD")
	write(map[string]string{"sum.py": "def total(x):\n    return 2 + 0\n", "tests/test_sum.py": "x = 2\n"})
	git("commit", "-q", "-m", "Fix crash that no test can show")

	r, err := gitx.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	o := AgentOptions{Test: "sh run.sh", Tasks: 5, Limit: time.Minute, MaxCost: 1, Log: io.Discard, Command: filepath.Join(t.TempDir(), "agent")}
	// A script, because some systems tell their tools apart by name, and
	// those do not work under another one.
	o.Moor = filepath.Join(t.TempDir(), "moor")
	if err := os.WriteFile(o.Moor, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ts, err := AgentTasks(r, o)
	if err != nil || len(ts) != 1 || ts[0].Hash != fix {
		t.Fatalf("want the one fix its tests can judge: %+v %v", ts, err)
	}
	script := `#!/bin/sh
git log --all --format=%s | grep -q 'Fix wrong' && exit 3
git cat-file -e ` + fix + ` 2>/dev/null && exit 4
[ -e tests/test_sum.py ] && exit 5
case "$*" in *"Bash(sh run.sh)"*"--setting-sources project --strict-mcp-config"*) ;; *) exit 6;; esac
if ! moor x >/dev/null 2>&1; then
  [ -e .moor ] && exit 7
  grep -rlqi moor CLAUDE.md AGENTS.md .mcp.json .claude 2>/dev/null && exit 8
fi
[ -e CLAUDE.md ] && moor x && echo 'return 2' > sum.py
echo '{"num_turns":3,"total_cost_usd":0.5,"usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":4,"output_tokens":8}}' > out
cat out
`
	if err := os.WriteFile(o.Command, []byte(strings.Replace(script, "moor x &&", "moor x >/dev/null &&", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, moor := range []bool{false, true} {
		run := Attempt(r, ts[0], moor, o)
		if run.Error != "" || run.Solved != moor || run.Fresh != 3 || run.Cached != 4 || run.Output != 8 || run.Turns != 3 || run.Cost != 0.5 {
			t.Errorf("moorline %v: %+v", moor, run)
		}
	}
	o.Command = "/nonexistent"
	if run := Attempt(r, ts[0], true, o); run.Error == "" || run.Solved {
		t.Errorf("a broken agent must be reported: %+v", run)
	}
	if s := git("status", "--porcelain"); s != "" {
		t.Errorf("the project itself changed: %s", s)
	}
}

func TestFunctionScores(t *testing.T) {
	dir := t.TempDir()
	run := func(a ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("init", "-q", "-b", "main")
	for _, c := range [][2]string{{"Add shop code for orders", "return 1"}, {"Count refunded orders right", "return 2"}} {
		os.WriteFile(filepath.Join(dir, "a.py"), []byte("def refunded_orders(x):\n    "+c[1]+"\n\n\ndef menu():\n    return 0\n"), 0o644)
		run("add", "-A")
		run("commit", "-q", "-m", c[0])
	}
	r, err := gitx.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ss, n, err := Functions(r, 10, 0, DefaultBudgets)
	if err != nil || n != 1 || len(ss) != 4 {
		t.Fatalf("%+v %d %v", ss, n, err)
	}
	if ss[0].Named != 1 || ss[1].Full != 1 || ss[2].Tokens <= ss[3].Tokens {
		t.Errorf("%+v", ss)
	}
}

// A run that was cut off reports no cost. It must not make its side look
// cheaper.
func TestCompareLeavesOutBrokenRuns(t *testing.T) {
	got := Compare([]AgentRun{
		{Task: "a", Solved: true, Fresh: 10, Cost: 1}, {Task: "a", Moor: true, Solved: true, Fresh: 7, Cost: 0.5},
		{Task: "b", Solved: true, Fresh: 90, Cost: 9}, {Task: "b", Moor: true, Error: "signal: killed"},
	})
	without, with := got[0], got[1]
	if without.Solved != 2 || with.Solved != 1 || with.Broken != 1 || without.Tasks != 2 {
		t.Errorf("%+v", got)
	}
	if without.Compared != 1 || with.Compared != 1 || without.Cost != 1 || with.Cost != 0.5 || without.Fresh != 10 {
		t.Errorf("a task that one side did not finish counts: %+v", got)
	}
}
