package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/subbumachunuru/moorline/internal/work"
)

// ask sends tool calls to one server and returns the text of each answer.
func ask(t *testing.T, dir string, calls ...string) []string {
	t.Helper()
	var in, out bytes.Buffer
	for i, c := range calls {
		name, args, _ := strings.Cut(c, " ")
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`+"\n", i, name, args)
	}
	if err := Serve(dir, &in, &out); err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r struct {
			Result struct {
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal([]byte(l), &r); err != nil || len(r.Result.Content) != 1 {
			t.Fatalf("%v: %s", err, l)
		}
		texts = append(texts, r.Result.Content[0].Text)
	}
	return texts
}

func TestReadIsRememberedUntilTheAgentForgets(t *testing.T) {
	dir := project(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	const code = "{ return id }"
	const again = `moor_read {"request":"refund a payment"}`
	got := ask(t, dir, again, again, `moor_read {"request":"refund a payment","fresh":true}`)
	if !strings.Contains(got[0], code) || strings.Contains(got[1], code) || !strings.Contains(got[1], "src/refund.ts#refundPayment") || !strings.Contains(got[2], code) {
		t.Errorf("want the code, then its name, then the code: %q", got)
	}
	p, err := work.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s := ReadCode(p, "refund a payment", 1000, "s1", false); strings.Contains(s, code) {
		t.Error("the command line and the server do not share a session")
	}
	if s := ReadCode(p, "refund a payment", 1000, "", false); !strings.Contains(s, code) {
		t.Error("without a session, everything must be sent")
	}
	// After compaction the agent cannot see the code any more. That holds for
	// every session, because a server may not know which one it serves.
	ReadCode(p, "refund a payment", 1000, "other", false)
	hook(t, dir, "SessionStart", map[string]any{"source": "compact"})
	for _, id := range []string{"s1", "other"} {
		if s := ReadCode(p, "refund a payment", 1000, id, false); !strings.Contains(s, code) {
			t.Errorf("session %s: code the agent lost was not sent again", id)
		}
		if s := ReadCode(p, "refund a payment", 1000, id, false); strings.Contains(s, code) {
			t.Errorf("session %s: sent twice after the reset", id)
		}
	}
}

func TestDraftsWaitForApproval(t *testing.T) {
	dir := project(t)
	got := ask(t, dir,
		`moor_remember {"type":"lesson","title":"Refund ids repeat","body":"Seen once.","anchors":["src/refund.ts#refundPayment"],"draft":true,"source":"commit 1a2b3c4d5"}`,
		`moor_show {"target":"refundPayment"}`,
		`moor_approve {"id":"refund-ids-repeat"}`,
		`moor_show {"target":"refundPayment"}`,
		`moor_approve {"id":"refund-ids-repeat"}`,
		`moor_area {}`,
		`moor_area {"path":".","summary":"Refunds money."}`,
		`moor_area {"path":"src/refund.ts"}`,
		`moor_review {"pack":true}`)
	if strings.Contains(got[1], "Refund ids repeat") || !strings.Contains(got[3], "Refund ids repeat") {
		t.Errorf("a draft was used, or an approved note was not: %q", got)
	}
	for i, want := range map[int]string{4: "there is no draft", 5: ".  1 files, summary missing", 6: "Saved .moor/notes/area-top.md", 7: "Refunds money.", 8: "Review pack: "} {
		if !strings.Contains(got[i], want) {
			t.Errorf("answer %d: want %q in %q", i, want, got[i])
		}
	}
}

// A subagent has its parent's session id. What it reads with fresh must not
// count as seen by the parent.
func TestFreshReadsLeaveNoTrace(t *testing.T) {
	p, err := work.Open(project(t))
	if err != nil {
		t.Fatal(err)
	}
	const code = "{ return id }"
	if s := ReadCode(p, "refund a payment", 1000, "parent", true); !strings.Contains(s, code) {
		t.Fatal(s)
	}
	if s := ReadCode(p, "refund a payment", 1000, "parent", false); !strings.Contains(s, code) {
		t.Errorf("the parent was told it had seen what only its subagent saw:\n%s", s)
	}
}

// Different folders can give the same note id.
func TestAreaSummariesDoNotOverwriteEachOther(t *testing.T) {
	dir := project(t)
	dirs := []string{"a-b/c", "a/b-c", "日本", "中文"}
	for _, d := range dirs {
		for i := 0; i < 4; i++ {
			src := ""
			for j := 0; j < 80; j++ {
				src += fmt.Sprintf("export function f%d_%d(x: number) {\n  return x + %d\n}\n", i, j, j)
			}
			write(t, dir, map[string]string{fmt.Sprintf("%s/m%d.ts", d, i): src})
		}
	}
	save := func(d, text string) {
		t.Helper()
		p, err := work.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SaveArea(p, d, text); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range dirs {
		save(d, "First "+d)
	}
	save("a/b-c", "Second a/b-c") // replaces its own, and no other
	p, err := work.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Areas) != len(dirs) || len(p.NoteErrs) > 0 {
		t.Errorf("%d summaries, errors %v", len(p.Areas), p.NoteErrs)
	}
	for _, d := range dirs {
		want := "First " + d
		if d == "a/b-c" {
			want = "Second " + d
		}
		if n := p.Areas[d]; n == nil || n.Body != want {
			t.Errorf("%s: %+v", d, n)
		}
	}
}
