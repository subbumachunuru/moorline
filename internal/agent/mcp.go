package agent

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/notes"
	"github.com/subbumachunuru/moorline/internal/work"
)

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	run         func(p *work.Project, a toolArgs) (string, error)
}

type toolArgs struct {
	Request string   `json:"request"`
	Budget  int      `json:"budget"`
	Target  string   `json:"target"`
	Depth   int      `json:"depth"`
	Base    string   `json:"base"`
	Type    string   `json:"type"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Anchors []string `json:"anchors"`
	Terms   []string `json:"terms"`
	ID      string   `json:"id"`
	PR      int      `json:"pr"`
	Fresh   bool     `json:"fresh"`
	Pack    bool     `json:"pack"`
	Path    string   `json:"path"`
	Summary string   `json:"summary"`
	Source  string   `json:"source"`
	Finding string   `json:"finding"`
	Draft   bool     `json:"draft"`
	Skip    []string `json:"skip"`
	dir     string
	session string
}

func schema(required string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if required != "" {
		s["required"] = strings.Split(required, ",")
	}
	return s
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
func num(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func list(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

var tools = []tool{
	{"moor_context", "Find where to start. Give the request in plain words and get the files, symbols, tests and project notes that matter. Use this before searching by hand.",
		schema("request", map[string]any{"request": str("what needs doing, in plain words"), "budget": num(fmt.Sprintf("most tokens to return, default %d", work.ContextBudget))}),
		func(p *work.Project, a toolArgs) (string, error) {
			if a.Budget <= 0 {
				a.Budget = work.ContextBudget
			}
			c := p.Context(a.Request, a.Budget, nil)
			if c.Text == "" {
				return "Nothing in this project matches those words.", nil
			}
			return c.Text, nil
		}},
	{"moor_read", "Read the code a request is about, without opening whole files: the functions that fit best in full, what is around them by name, all within a token limit. Code that this session has seen and that did not change is only named; set fresh if you cannot see it.",
		schema("request", map[string]any{"request": str("what you need to understand or change, in plain words"), "budget": num(fmt.Sprintf("most tokens to return, default %d", work.ReadBudget)), "fresh": flag("print everything again")}),
		func(p *work.Project, a toolArgs) (string, error) {
			if strings.TrimSpace(a.Request) == "" {
				return "", errors.New("say what you need")
			}
			if a.Budget <= 0 {
				a.Budget = work.ReadBudget
			}
			if s := ReadCode(p, a.Request, max(a.Budget, 200), a.session, a.Fresh); s != "" {
				return s, nil
			}
			return "Nothing in this project matches those words.", nil
		}},
	{"moor_area", "Learn what one part of the project is for: its summary, entry points, what uses it, past bugs and notes. Without a path, list all areas. With a summary, save it: at most a few sentences on purpose, structure and traps, after reading the code.",
		schema("", map[string]any{"path": str("folder, or a file in it"), "summary": str("new summary to save for this area")}),
		func(p *work.Project, a toolArgs) (string, error) {
			if a.Path == "" {
				var b strings.Builder
				for _, x := range p.AreaList() {
					fmt.Fprintf(&b, "%s  %d files, summary %s\n", x.Path, x.Files, x.State)
				}
				return b.String(), nil
			}
			x, err := p.AreaPage(a.Path)
			if err != nil {
				return "", err
			}
			if a.Summary != "" {
				n, err := SaveArea(p, x.Path, a.Summary)
				if err != nil {
					return "", err
				}
				return "Saved " + notes.Dir + "/" + n.ID + ".md", nil
			}
			return x.Text(), nil
		}},
	{"moor_learn", "Find past commits that explain what broke here and why, to turn them into notes. Show drafts to the user, and save only the ones they accept. With skip, never show those commits again.",
		schema("", map[string]any{"skip": list("commits that hold nothing worth keeping")}),
		func(p *work.Project, a toolArgs) (string, error) {
			if len(a.Skip) > 0 {
				return "Skipped.", p.Skip(a.Skip)
			}
			cs, err := p.Learn(6)
			if err != nil {
				return "", err
			}
			return work.LearnText(cs), nil
		}},
	{"moor_show", "Print one definition, who uses it and its notes, without opening the whole file. Give a file path to get its outline.",
		schema("target", map[string]any{"target": str("Symbol, Owner.Method, path, or path#Symbol")}),
		func(p *work.Project, a toolArgs) (string, error) { return p.Show(a.Target) }},
	{"moor_impact", "List what a change would reach: callers, tests to run, files that usually change too. Use it before changing a signature or deleting code.",
		schema("target", map[string]any{"target": str("Symbol, path, or path#Symbol"), "depth": num("how many steps of callers to follow, default 2")}),
		func(p *work.Project, a toolArgs) (string, error) {
			if a.Depth <= 0 {
				a.Depth = 2
			}
			im, err := p.Impact([]string{a.Target}, min(a.Depth, 6))
			if err != nil {
				return "", err
			}
			return im.Text(), nil
		}},
	{"moor_plan", "List the corner cases of a feature before writing it: what the code it touches already handles and what it does not, values that need a decision, bugs fixed there before, and tests to extend.",
		schema("request", map[string]any{"request": str("what to build or change, in plain words")}),
		func(p *work.Project, a toolArgs) (string, error) {
			if strings.TrimSpace(a.Request) == "" {
				return "", errors.New("say what to build")
			}
			return p.Plan(a.Request).Text(), nil
		}},
	{"moor_review", "Rate a change and show where to look: removed checks, lost error handling, moved limits, places that were not updated, missing tests, and a question for each risky line. Works on the current branch, another branch, a commit or a pull request.",
		schema("", map[string]any{"target": str("branch or commit, default the current work"), "pr": num("pull request number at origin"), "base": str("revision to compare with, default the main branch"),
			"pack": flag("return the changed code with its callers, tests, lessons and questions, ready for one reviewer"), "budget": num(fmt.Sprintf("with pack, most tokens to return, default %d", work.PackBudget))}),
		func(_ *work.Project, a toolArgs) (string, error) {
			p, rv, err := work.Reviewed(a.dir, work.Target{Rev: a.Target, PR: a.PR, Base: a.Base})
			if err != nil {
				return "", err
			}
			if a.Pack {
				if a.Budget <= 0 {
					a.Budget = work.PackBudget
				}
				return p.Pack(rv, max(a.Budget, work.PackLeast))
			}
			return rv.Text(12), nil
		}},
	{"moor_check", "Check the current change before finishing: removed checks, lost error handling, project rules, callers and values that were missed, secrets, copied code, and notes that are no longer true.",
		schema("", map[string]any{"base": str("revision to compare with, default the main branch")}),
		func(p *work.Project, a toolArgs) (string, error) {
			base, err := work.Base(p.Repo, a.Base)
			if err != nil {
				return "", err
			}
			fs, err := p.Check(base, "")
			if err != nil {
				return "", err
			}
			if len(fs) == 0 {
				return "Nothing to fix.", nil
			}
			var b strings.Builder
			for _, f := range fs {
				b.WriteString(f.String() + "\n")
			}
			return b.String(), nil
		}},
	{"moor_peers", "Show other branches and worktrees that change the same code as this one.",
		schema("", map[string]any{}),
		func(p *work.Project, a toolArgs) (string, error) {
			peers, err := p.Peers()
			if err != nil {
				return "", err
			}
			if len(peers) == 0 {
				return "No other branch or worktree touches what this one changes.", nil
			}
			return PeersText(peers, 20), nil
		}},
	{"moor_remember", "Save something the code cannot say: why a choice was made, a rule the owner stated, a trap, a lesson from a bug, or a review finding that was checked and is wrong (dismissed). Tie it to the code it is about, so moorline can tell when it goes stale.",
		schema("type,title,body", map[string]any{
			"type": map[string]any{"type": "string", "enum": []string{"decision", "rule", "gotcha", "concept", notes.Lesson, notes.Dismissed}}, "title": str("one short sentence"),
			"body": str("the why, in a few sentences"), "anchors": list("path or path#Symbol this is about"), "terms": list("other words people use for this"),
			"source": str("where a lesson comes from, such as a commit"), "finding": str("for dismissed: the kind of moor check finding it answers, such as guard"),
			"draft": flag("keep it out of use until the user approves it")}),
		func(p *work.Project, a toolArgs) (string, error) {
			n := &notes.Note{Type: a.Type, Title: a.Title, Body: a.Body, Terms: a.Terms, Source: a.Source, Finding: a.Finding, Draft: a.Draft}
			for _, t := range a.Anchors {
				n.Anchors = append(n.Anchors, notes.Anchor{Target: t})
			}
			if err := Remember(p, n); err != nil {
				return "", err
			}
			return "Saved " + notes.Dir + "/" + n.ID + ".md", nil
		}},
	{"moor_approve", "Put a draft note into use. Only after the user has said yes to that note.",
		schema("id", map[string]any{"id": str("note id")}),
		func(p *work.Project, a toolArgs) (string, error) { return "Approved " + a.ID, Approve(p, a.ID) }},
	{"moor_verify", "Confirm that a note is still true for the code as it is now. Read both first.",
		schema("id", map[string]any{"id": str("note id")}),
		func(p *work.Project, a toolArgs) (string, error) { return "Verified " + a.ID, Verify(p, a.ID) }},
}

// Remember checks, fingerprints and saves a new note.
func Remember(p *work.Project, n *notes.Note) error {
	if n.ID == "" {
		n.ID = notes.Slug(n.Title)
	}
	if n.Severity == "" {
		n.Severity = "warn"
	}
	if notes.Exists(p.Repo.Root, n.ID) {
		return fmt.Errorf("note %q already exists: edit %s/%s.md instead", n.ID, notes.Dir, n.ID)
	}
	if err := n.Verify(p.Ix); err != nil {
		return err
	}
	return n.Save(p.Repo.Root)
}

// Verify stamps a note as true for today's code.
func Verify(p *work.Project, id string) error {
	for _, n := range p.AllNotes() {
		if n.ID == id {
			if err := n.Verify(p.Ix); err != nil {
				return err
			}
			return n.Save(p.Repo.Root)
		}
	}
	return fmt.Errorf("there is no note %q", id)
}

// Approve puts a draft into use, for the code as it is now.
func Approve(p *work.Project, id string) error {
	for _, n := range p.Drafts {
		if n.ID == id {
			n.Draft = false
			if err := n.Verify(p.Ix); err != nil {
				return err
			}
			return n.Save(p.Repo.Root)
		}
	}
	return fmt.Errorf("there is no draft %q", id)
}

// SaveArea writes or replaces the summary of an area.
func SaveArea(p *work.Project, dir, body string) (*notes.Note, error) {
	n := p.AreaNote(dir, work.HideSecrets(body))
	if n.Body == "" {
		return nil, errors.New("the summary is empty")
	}
	if err := n.Verify(p.Ix); err != nil {
		return nil, err
	}
	return n, n.Save(p.Repo.Root)
}

const latestProtocol = "2025-06-18"

var protocols = map[string]bool{"2024-11-05": true, "2025-03-26": true, latestProtocol: true}

// Serve speaks the Model Context Protocol over stdio: one JSON message a line.
func Serve(dir string, in io.Reader, out io.Writer) error {
	// One server serves one agent session. Claude Code names it.
	session := os.Getenv("CLAUDE_CODE_SESSION_ID")
	if session == "" {
		session = fmt.Sprintf("mcp-%d-%d", os.Getpid(), time.Now().UnixNano())
	}
	br := bufio.NewReader(in)
	enc := json.NewEncoder(out)
	for {
		line, err := br.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			if resp := handle(dir, session, line); resp != nil {
				if err := enc.Encode(resp); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func handle(dir, session string, line []byte) map[string]any {
	reply := func(id json.RawMessage, key string, v any) map[string]any {
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		return map[string]any{"jsonrpc": "2.0", "id": id, key: v}
	}
	fail := func(id json.RawMessage, code int, msg string) map[string]any {
		return reply(id, "error", map[string]any{"code": code, "message": msg})
	}
	var q rpcRequest
	if err := json.Unmarshal(line, &q); err != nil {
		return fail(nil, -32700, "not valid JSON")
	}
	if len(q.ID) == 0 {
		return nil // a notification
	}
	switch q.Method {
	case "initialize":
		var a struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(q.Params, &a)
		if !protocols[a.ProtocolVersion] {
			a.ProtocolVersion = latestProtocol
		}
		return reply(q.ID, "result", map[string]any{
			"protocolVersion": a.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "moorline", "version": index.Version},
			"instructions":    "Call moor_context at the start of a task, moor_read to read the code it is about instead of whole files, moor_plan before building a feature, moor_impact before changing a signature, and moor_check before finishing. Use moor_review to review a branch or pull request.",
		})
	case "ping":
		return reply(q.ID, "result", map[string]any{})
	case "tools/list":
		return reply(q.ID, "result", map[string]any{"tools": tools})
	case "tools/call":
		var a struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(q.Params, &a); err != nil {
			return fail(q.ID, -32602, "bad parameters")
		}
		for _, t := range tools {
			if t.Name == a.Name {
				text, err := call(dir, session, t, a.Arguments)
				res := map[string]any{"isError": err != nil}
				if err != nil {
					text = err.Error()
				}
				res["content"] = []map[string]string{{"type": "text", "text": text}}
				return reply(q.ID, "result", res)
			}
		}
		return fail(q.ID, -32602, "unknown tool "+a.Name)
	}
	return fail(q.ID, -32601, "unknown method "+q.Method)
}

func call(dir, session string, t tool, raw json.RawMessage) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s failed: %v", t.Name, r)
		}
	}()
	var a toolArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("bad arguments: %w", err)
		}
	}
	p, err := work.Open(dir) // reloaded each time, so answers match the files on disk
	if err != nil {
		return "", err
	}
	a.dir, a.session = dir, session
	return t.run(p, a)
}
