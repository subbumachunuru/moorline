package evalx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/subbumachunuru/moorline/internal/agent"
	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/notes"
)

// Task is a past bug fix to do again. The agent sees the message and the code
// from before the fix. The tests that came with the fix decide whether it is
// solved, and the agent never sees them.
type Task struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	parent  string
	prompt  string
	tests   []string
}

// AgentRun is one attempt at a task.
type AgentRun struct {
	Task   string  `json:"task"`
	Moor   bool    `json:"with_moorline"`
	Solved bool    `json:"solved"`
	Fresh  int     `json:"input_tokens"`  // read for the first time
	Cached int     `json:"cached_tokens"` // read again from the cache
	Output int     `json:"output_tokens"`
	Cost   float64 `json:"cost_usd"`
	Turns  int     `json:"turns"`
	Error  string  `json:"error,omitempty"`
}

// AgentOptions says how to run the test.
type AgentOptions struct {
	Command string // the agent, such as "claude"
	Model   string
	Test    string // the project's test command, run in a shell
	Tasks   int
	Moor    string // path of the moor to give the agent
	Limit   time.Duration
	MaxCost float64 // most dollars for one run
	Log     io.Writer
}

const (
	testLimit  = 5 * time.Minute
	maxTurns   = "40"
	plainTools = "Read,Edit,Write,MultiEdit,Grep,Glob"
	noMoor     = "#!/bin/sh\necho 'moor: command not found' >&2\nexit 127\n"
)

// AgentTasks finds past fixes that can be judged: their tests fail on the
// code from before the fix, and pass on the code after it. It runs the
// project's own tests, in copies outside the working tree.
func AgentTasks(r *gitx.Repo, o AgentOptions) ([]Task, error) {
	head := r.Head()
	if head == "" {
		return nil, fmt.Errorf("this repository has no commits yet")
	}
	ms, err := r.Messages(head, index.HistoryDepth)
	if err != nil {
		return nil, err
	}
	var out []Task
	tried := 0
	for _, m := range ms {
		if len(out) == o.Tasks || tried == o.Tasks*5 {
			break
		}
		if m.Parent == "" || !index.IsFix(m.Subject) || len(lang.Words(m.Subject)) < 3 {
			continue
		}
		files, err := r.Changed(m.Parent, m.Hash)
		if err != nil {
			return nil, err
		}
		t := Task{Hash: m.Hash, Subject: m.Subject, parent: m.Parent}
		source := 0
		for _, f := range files {
			if code(f) {
				source++
			} else if lang.IsTest(f) {
				t.tests = append(t.tests, f)
			}
		}
		if source == 0 || source > 4 || len(t.tests) == 0 || len(files) > 10 {
			continue
		}
		t.prompt = "Fix this problem in the project in the current folder:\n\n" + strings.TrimSpace(m.Subject+"\n\n"+m.Body) +
			"\n\nChange the code so that the problem is gone. Do not only describe the change: make it. " + howToTest(o.Test)
		tried++
		good, err := judge(r, t, m.Hash, o)
		if err != nil {
			return nil, err
		}
		if !good {
			continue
		}
		if bad, err := judge(r, t, m.Parent, o); err != nil {
			return nil, err
		} else if bad {
			continue // the tests pass without the fix, so they prove nothing
		}
		out = append(out, t)
		fmt.Fprintf(o.Log, "task %d: %.9s %s\n", len(out), t.Hash, t.Subject)
	}
	return out, nil
}

// testTool lets the agent run the project's tests, and nothing else. It is ""
// for a command that a permission rule cannot hold.
func testTool(cmd string) string {
	if strings.ContainsAny(cmd, "(),*:\n") {
		return ""
	}
	return "Bash(" + cmd + ")"
}

func howToTest(cmd string) string {
	if testTool(cmd) == "" {
		return "You cannot run commands to test it."
	}
	return "You can run the tests with exactly this command, and no other: " + cmd
}

// judge runs the tests of a fix on another version of the code.
func judge(r *gitx.Repo, t Task, commit string, o AgentOptions) (bool, error) {
	dir, err := copyAt(r, commit)
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	return passes(r, t, dir, o)
}

func passes(r *gitx.Repo, t Task, dir string, o AgentOptions) (bool, error) {
	for _, f := range t.tests {
		b, err := r.Blobs([]string{t.Hash + ":" + f})
		if err != nil {
			return false, err
		}
		to := filepath.Join(dir, filepath.FromSlash(f))
		text, ok := b[t.Hash+":"+f]
		if !ok { // the fix removed this test
			os.Remove(to)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return false, err
		}
		if err := os.WriteFile(to, text, 0o644); err != nil {
			return false, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", o.Test)
	cmd.Dir = dir
	cmd.WaitDelay = 10 * time.Second
	return cmd.Run() == nil, nil
}

// copyAt makes a copy of the repository at a commit. It keeps the history up
// to that commit, and no name leads to anything later.
func copyAt(r *gitx.Repo, commit string) (string, error) {
	dir, err := os.MkdirTemp("", "moor-agent-")
	if err != nil {
		return "", err
	}
	git := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %s", args[0], bytes.TrimSpace(b))
		}
		return nil
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "protocol.file.allow=always", "fetch", "-q", "--no-tags", "--upload-pack", "git -c uploadpack.allowAnySHA1InWant=true upload-pack", r.Root, commit},
		{"reset", "-q", "--hard", "FETCH_HEAD"},
	} {
		if err := git(args...); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	os.Remove(filepath.Join(dir, ".git", "FETCH_HEAD"))
	return dir, nil
}

// Attempt lets the agent work on one task, with or without moorline.
func Attempt(r *gitx.Repo, t Task, moor bool, o AgentOptions) AgentRun {
	run := AgentRun{Task: t.Hash[:9], Moor: moor}
	fail := func(err error) AgentRun {
		run.Error = err.Error()
		return run
	}
	dir, err := copyAt(r, t.parent)
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	// Only the project's own settings count, and no other server: what this
	// computer has set up, which may be moorline, must not reach either side.
	allowed := plainTools
	if t := testTool(o.Test); t != "" {
		allowed += "," + t
	}
	bin, err := os.MkdirTemp("", "moor-bin-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(bin)
	env := append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if moor {
		if err := os.Symlink(o.Moor, filepath.Join(bin, "moor")); err != nil {
			return fail(err)
		}
		if _, err := agent.Install(dir, []string{"claude"}, false); err != nil {
			return fail(err)
		}
		// Commands do the same as the MCP server, without asking for it.
		allowed += ",Bash(moor:*)"
	} else {
		if err := withoutMoor(dir); err != nil {
			return fail(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "moor"), []byte(noMoor), 0o755); err != nil {
			return fail(err)
		}
	}
	args := []string{"-p", t.prompt, "--output-format", "json", "--permission-mode", "acceptEdits", "--allowedTools", allowed, "--max-turns", maxTurns, "--max-budget-usd", fmt.Sprintf("%.2f", o.MaxCost),
		"--setting-sources", "project", "--strict-mcp-config"}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.Limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.Command, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = 10 * time.Second
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	var res struct {
		IsError bool    `json:"is_error"`
		Result  string  `json:"result"`
		Cost    float64 `json:"total_cost_usd"`
		Turns   int     `json:"num_turns"`
		Usage   struct {
			Input  int `json:"input_tokens"`
			Write  int `json:"cache_creation_input_tokens"`
			Read   int `json:"cache_read_input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(out, &res) != nil {
		if err == nil {
			err = fmt.Errorf("the agent's answer is not JSON")
		}
		return fail(fmt.Errorf("%w: %.300s", err, bytes.TrimSpace(errb.Bytes())))
	}
	run.Fresh, run.Cached, run.Output = res.Usage.Input+res.Usage.Write, res.Usage.Read, res.Usage.Output
	run.Cost, run.Turns = res.Cost, res.Turns
	if res.IsError {
		run.Error = fmt.Sprintf("%.300s", res.Result)
	}
	if run.Solved, err = passes(r, t, dir, o); err != nil {
		return fail(err)
	}
	return run
}

// withoutMoor takes out all that moorline put into a project, for one that
// used it already: its notes, guides, hooks, commands and servers.
func withoutMoor(dir string) error {
	if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(filepath.Dir(notes.Dir)))); err != nil {
		return err
	}
	_, err := agent.Install(dir, agent.TargetNames, true)
	return err
}

// Side is how the agent did with moorline, or without it.
type Side struct {
	Moor   bool
	Tasks  int
	Solved int
	Broken int // stopped with an error or at a limit
	// These count only the tasks that both sides finished. A run that was cut
	// off reports no cost, and must not look cheap.
	Compared                     int
	Fresh, Cached, Output, Turns int
	Cost                         float64
}

// Compare adds up runs, first those without moorline.
func Compare(runs []AgentRun) [2]Side {
	broken := map[string]bool{}
	for _, r := range runs {
		broken[r.Task] = broken[r.Task] || r.Error != ""
	}
	out := [2]Side{{}, {Moor: true}}
	for _, r := range runs {
		s := &out[0]
		if r.Moor {
			s = &out[1]
		}
		s.Tasks++
		if r.Solved {
			s.Solved++
		}
		if r.Error != "" {
			s.Broken++
		}
		if !broken[r.Task] {
			s.Compared++
			s.Fresh, s.Cached, s.Output, s.Turns, s.Cost = s.Fresh+r.Fresh, s.Cached+r.Cached, s.Output+r.Output, s.Turns+r.Turns, s.Cost+r.Cost
		}
	}
	return out
}
