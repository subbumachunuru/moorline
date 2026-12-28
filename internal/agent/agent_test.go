package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const reviewFile = ".claude/commands/moor-review.md"

func setup(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, files)
	for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "start"}} {
		cmd := exec.Command("git", a...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return dir
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func read(t *testing.T, dir, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, p))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func project(t *testing.T) string {
	return setup(t, map[string]string{
		"src/refund.ts":       "export function refundPayment(id: string) { return id }\n",
		".moor/notes/log.md":  "---\ntype: rule\ntitle: Use the logger\nscope: src\nforbid: console\\.log\nseverity: error\n---\nLogs go to the logger.\n",
		".moor/notes/cent.md": "---\ntype: decision\ntitle: Refund payment in cents\nterms: refund\n---\nFloats lost pennies.\n",
	})
}

func hook(t *testing.T, dir, event string, more map[string]any) string {
	t.Helper()
	in := map[string]any{"session_id": "s1", "cwd": dir, "hook_event_name": event}
	for k, v := range more {
		in[k] = v
	}
	b, _ := json.Marshal(in)
	var out bytes.Buffer
	if err := Hook(bytes.NewReader(b), &out); err != nil {
		t.Fatal(err)
	}
	if out.Len() > 0 && !json.Valid(out.Bytes()) {
		t.Fatalf("not JSON: %s", out.String())
	}
	return out.String()
}

func TestHooksTellOnceAndNeverLoop(t *testing.T) {
	dir := project(t)
	ask := map[string]any{"prompt": "refund payment fails for customers"}
	first := hook(t, dir, "UserPromptSubmit", ask)
	if !strings.Contains(first, "src/refund.ts") || !strings.Contains(first, "Floats lost pennies") {
		t.Errorf("prompt: %s", first)
	}
	if again := hook(t, dir, "UserPromptSubmit", ask); strings.Contains(again, "Floats lost pennies") {
		t.Error("repeated a note")
	}
	hook(t, dir, "SessionStart", map[string]any{"source": "compact"})
	if again := hook(t, dir, "UserPromptSubmit", ask); !strings.Contains(again, "Floats lost pennies") {
		t.Error("after compaction the note must be shown again")
	}
	for _, p := range []string{"yes", "go on please", "/review the refund payment code"} {
		if out := hook(t, dir, "UserPromptSubmit", map[string]any{"prompt": p}); out != "" {
			t.Errorf("%q should be silent, got %s", p, out)
		}
	}
	if out := hook(t, dir, "Stop", nil); out != "" {
		t.Errorf("stop without changes: %s", out)
	}
	write(t, dir, map[string]string{"src/refund.ts": "export function refundPayment(id: string) {\n  console.log(id)\n  return id\n}\n"})
	edit := map[string]any{"tool_input": map[string]any{"file_path": filepath.Join(dir, "src/refund.ts")}}
	if out := hook(t, dir, "PostToolUse", edit); !strings.Contains(out, "Use the logger") {
		t.Errorf("edit: %s", out)
	}
	if out := hook(t, dir, "PostToolUse", edit); out != "" {
		t.Errorf("edit repeated itself: %s", out)
	}
	if out := hook(t, dir, "Stop", map[string]any{"stop_hook_active": true}); out != "" {
		t.Errorf("stop must not hold twice in a row: %s", out)
	}
	if out := hook(t, dir, "Stop", nil); !strings.Contains(out, `"decision":"block"`) {
		t.Errorf("stop: %s", out)
	}
	if out := hook(t, dir, "Stop", nil); out != "" {
		t.Errorf("stop held twice for the same thing: %s", out)
	}
}

func TestHookOutsideARepo(t *testing.T) {
	in := `{"session_id":"x","cwd":` + string(must(json.Marshal(t.TempDir()))) + `,"hook_event_name":"UserPromptSubmit","prompt":"fix the broken refund flow"}`
	var out bytes.Buffer
	Hook(strings.NewReader(in), &out)
	if out.Len() > 0 {
		t.Errorf("got %s", out.String())
	}
}

func must(b []byte, _ error) []byte { return b }

func TestMCP(t *testing.T) {
	dir := project(t)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"moor_context","arguments":{"request":"refund a payment"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"moor_remember","arguments":{"type":"gotcha","title":"Refund twice","body":"b","anchors":["src/refund.ts#refundPayment"]}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"moor_remember","arguments":{"type":"gotcha","title":"Nowhere","body":"b","anchors":["src/refund.ts#nope"]}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"moor_show","arguments":{"target":"refundPayment"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"moor_plan","arguments":{"request":"refund a payment"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"moor_review","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"moor_review","arguments":{"target":"no-such-branch"}}}`,
		`{"jsonrpc":"2.0","id":"x","method":"nope"}`,
		`not json`,
	}, "\n")
	var out bytes.Buffer
	if err := Serve(dir, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{`"protocolVersion":"2025-03-26"`, "moor_impact", "src/refund.ts", "Saved .moor/notes/refund-twice.md", `"isError":true`, "Refund twice", "is the money moved once?", "Risk: low", "unknown revision", "-32601", "-32700"}
	if len(lines) != len(want) {
		t.Fatalf("%d replies, want %d:\n%s", len(lines), len(want), out.String())
	}
	for i := range want {
		if !strings.Contains(lines[i], want[i]) {
			t.Errorf("reply %d: want %q in %s", i, want[i], lines[i])
		}
	}
	if !strings.Contains(read(t, dir, ".moor/notes/refund-twice.md"), "anchor: src/refund.ts#refundPayment sig=") {
		t.Error("the note has no fingerprint")
	}
}

func TestNotesStayInTheirFolder(t *testing.T) {
	dir := project(t)
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"moor_verify","arguments":{"id":"../../x"}}}`
	var out bytes.Buffer
	Serve(dir, strings.NewReader(in), &out)
	if !strings.Contains(out.String(), `"isError":true`) {
		t.Error(out.String())
	}
}

func TestInstallKeepsWhatIsThereAndUninstallRestoresIt(t *testing.T) {
	dir := t.TempDir()
	before := map[string]string{
		"CLAUDE.md":             "# My project\n\nBe nice.\n",
		".claude/settings.json": "{\n  \"model\": \"x\",\n  \"hooks\": {\n    \"Stop\": [\n      {\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"say <done> && true\"\n          }\n        ]\n      }\n    ]\n  },\n  \"allow\": [\n    1.50\n  ]\n}\n",
	}
	write(t, dir, before)
	if _, err := Install(dir, TargetNames, false); err != nil {
		t.Fatal(err)
	}
	s := read(t, dir, ".claude/settings.json")
	for _, want := range []string{"say <done> && true", "moor hook", "UserPromptSubmit", "1.50"} {
		if !strings.Contains(s, want) {
			t.Errorf("settings lost or miss %q:\n%s", want, s)
		}
	}
	if strings.Index(s, `"model"`) > strings.Index(s, `"hooks"`) {
		t.Error("key order changed")
	}
	if !strings.Contains(read(t, dir, ".vscode/mcp.json"), `"servers"`) {
		t.Error("copilot needs the servers key")
	}
	wrote, err := Install(dir, TargetNames, false)
	if err != nil || len(wrote) > 0 {
		t.Errorf("a second install changed %v (%v)", wrote, err)
	}
	if _, err := Install(dir, TargetNames, true); err != nil {
		t.Fatal(err)
	}
	for p, want := range before {
		if got := read(t, dir, p); got != want {
			t.Errorf("%s after uninstall:\n%s", p, got)
		}
	}
	for _, p := range []string{"AGENTS.md", "GEMINI.md", ".mcp.json", ".cursor/mcp.json", reviewFile} {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			t.Errorf("%s was left behind", p)
		}
	}
}

func TestReviewCommand(t *testing.T) {
	dir := t.TempDir()
	if _, err := Install(dir, []string{"claude"}, false); err != nil {
		t.Fatal(err)
	}
	if s := read(t, dir, reviewFile); !strings.HasPrefix(s, "---\ndescription:") || !strings.Contains(s, "$ARGUMENTS") {
		t.Error("not a command Claude Code can read:", s)
	}
	mine := "my own way to review\n"
	write(t, dir, map[string]string{reviewFile: mine})
	for _, remove := range []bool{false, true} {
		if _, err := Install(dir, []string{"claude"}, remove); err != nil {
			t.Fatal(err)
		}
		if read(t, dir, reviewFile) != mine {
			t.Error("changed a command that somebody made their own")
		}
	}
}

func TestInstallRefusesBrokenSettings(t *testing.T) {
	dir := t.TempDir()
	bad := "{ // my comment\n \"a\": 1 }"
	write(t, dir, map[string]string{".claude/settings.json": bad})
	if _, err := Install(dir, []string{"claude"}, false); err == nil {
		t.Error("want an error")
	}
	if read(t, dir, ".claude/settings.json") != bad {
		t.Error("changed a file it could not read")
	}
}
