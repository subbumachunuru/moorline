package agent

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed guide.md
var guide string

// reviewCommand is the /moor-review command for Claude Code: rate, let the
// user pick models, review independently, verify, report.
//
//go:embed review.md
var reviewCommand string

// learnCommand is /moor-learn: turn history into lessons, with the user
// deciding what to keep. areasCommand is /moor-areas: write the summaries.
//
//go:embed learn.md
var learnCommand string

//go:embed areas.md
var areasCommand string

var commands = []struct{ file, text string }{
	{".claude/commands/moor-review.md", reviewCommand},
	{".claude/commands/moor-learn.md", learnCommand},
	{".claude/commands/moor-areas.md", areasCommand},
}

const commandMark = "<!-- Written by moorline."

const (
	beginMark = "<!-- moorline:begin -->"
	endMark   = "<!-- moorline:end -->"
	// A teammate without moor installed gets silence, not an error.
	hookCommand = "command -v moor >/dev/null 2>&1 || exit 0; moor hook"
)

type target struct {
	guide  string // file the agent reads
	mcp    string // JSON file that lists MCP servers
	mcpKey string
	hooks  bool
}

var targets = map[string]target{
	"claude":  {"CLAUDE.md", ".mcp.json", "mcpServers", true},
	"agents":  {"AGENTS.md", "", "", false},
	"cursor":  {"AGENTS.md", ".cursor/mcp.json", "mcpServers", false},
	"gemini":  {"GEMINI.md", ".gemini/settings.json", "mcpServers", false},
	"copilot": {".github/copilot-instructions.md", ".vscode/mcp.json", "servers", false},
}

// TargetNames lists the agents install knows.
var TargetNames = []string{"claude", "agents", "cursor", "gemini", "copilot"}

var hookEvents = []struct{ name, matcher string }{
	{"SessionStart", ""}, {"UserPromptSubmit", ""}, {"PostToolUse", "Edit|Write|MultiEdit"}, {"Stop", ""},
}

// Install connects agents to moorline, or disconnects them when remove is
// true. Text outside moorline's own markers and entries is never changed. It
// returns the files it wrote.
func Install(root string, names []string, remove bool) ([]string, error) {
	var wrote []string
	write := func(rel string, edit func(old []byte) ([]byte, error)) error {
		p := filepath.Join(root, filepath.FromSlash(rel))
		old, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if remove && old == nil {
			return nil
		}
		cur, err := edit(old)
		if err != nil {
			return fmt.Errorf("%s: %w (left as it was)", rel, err)
		}
		if string(cur) == string(old) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if len(cur) == 0 {
			err = os.Remove(p)
		} else {
			err = os.WriteFile(p, cur, 0o644)
		}
		wrote = append(wrote, rel)
		return err
	}
	for _, name := range names {
		t, ok := targets[name]
		if !ok {
			return wrote, fmt.Errorf("unknown agent %q: choose from %s", name, strings.Join(TargetNames, ", "))
		}
		if err := write(t.guide, func(old []byte) ([]byte, error) { return editGuide(string(old), remove) }); err != nil {
			return wrote, err
		}
		if t.mcp != "" {
			if err := write(t.mcp, func(old []byte) ([]byte, error) { return editMCP(old, t.mcpKey, remove) }); err != nil {
				return wrote, err
			}
		}
		if t.hooks {
			if err := write(".claude/settings.json", func(old []byte) ([]byte, error) { return editHooks(old, remove) }); err != nil {
				return wrote, err
			}
			for _, c := range commands {
				if err := write(c.file, func(old []byte) ([]byte, error) { return editCommand(old, c.text, remove), nil }); err != nil {
					return wrote, err
				}
			}
		}
	}
	return wrote, nil
}

// editCommand writes or removes a slash command, and leaves one that somebody
// made their own.
func editCommand(old []byte, text string, remove bool) []byte {
	if old != nil && !strings.Contains(string(old), commandMark) {
		return old
	}
	if remove {
		return nil
	}
	return []byte(text)
}

func editGuide(old string, remove bool) ([]byte, error) {
	block := beginMark + "\n" + strings.TrimSpace(guide) + "\n" + endMark
	i, j := strings.Index(old, beginMark), strings.Index(old, endMark)
	if (i < 0) != (j < 0) || j < i {
		return nil, fmt.Errorf("the moorline markers are damaged")
	}
	switch {
	case i < 0 && remove:
		return []byte(old), nil
	case i < 0 && strings.TrimSpace(old) == "":
		return []byte(block + "\n"), nil
	case i < 0:
		return []byte(strings.TrimRight(old, "\n") + "\n\n" + block + "\n"), nil
	case remove:
		rest := strings.TrimRight(old[:i], "\n") + "\n" + strings.TrimLeft(old[j+len(endMark):], "\n")
		if strings.TrimSpace(rest) == "" {
			rest = ""
		}
		return []byte(rest), nil
	}
	return []byte(old[:i] + block + old[j+len(endMark):]), nil
}

func parseSettings(old []byte) (*object, error) {
	if strings.TrimSpace(string(old)) == "" {
		return newObject(), nil
	}
	return decodeObject(old)
}

func editMCP(old []byte, key string, remove bool) ([]byte, error) {
	o, err := parseSettings(old)
	if err != nil {
		return nil, err
	}
	servers, err := o.child(key)
	if err != nil {
		return nil, err
	}
	if remove {
		if servers.vals["moorline"] == nil {
			return old, nil
		}
		servers.remove("moorline")
		if len(servers.keys) == 0 {
			o.remove(key)
		}
		if len(o.keys) == 0 {
			return nil, nil
		}
		return o.pretty()
	}
	if servers.vals["moorline"] != nil {
		return old, nil
	}
	s := newObject()
	s.set("command", "moor")
	s.set("args", []any{"mcp"})
	servers.set("moorline", s)
	return o.pretty()
}

func editHooks(old []byte, remove bool) ([]byte, error) {
	o, err := parseSettings(old)
	if err != nil {
		return nil, err
	}
	hooks, err := o.child("hooks")
	if err != nil {
		return nil, err
	}
	changed := false
	for _, ev := range hookEvents {
		list, ok := hooks.vals[ev.name].([]any)
		if !ok && hooks.vals[ev.name] != nil {
			return nil, fmt.Errorf("hooks.%s is not a list", ev.name)
		}
		var kept []any
		found := false
		for _, g := range list {
			if isOurs(g) {
				found = true
				if remove {
					changed = true
					continue
				}
			}
			kept = append(kept, g)
		}
		switch {
		case !remove && !found:
			h := newObject()
			h.set("type", "command")
			h.set("command", hookCommand)
			g := newObject()
			if ev.matcher != "" {
				g.set("matcher", ev.matcher)
			}
			g.set("hooks", []any{h})
			hooks.set(ev.name, append(kept, g))
			changed = true
		case remove && found && len(kept) == 0:
			hooks.remove(ev.name)
		case remove && found:
			hooks.set(ev.name, kept)
		}
	}
	if !changed {
		return old, nil
	}
	if len(hooks.keys) == 0 {
		o.remove("hooks")
	}
	if len(o.keys) == 0 {
		return nil, nil
	}
	return o.pretty()
}

// isOurs is true for a hook group that holds only moorline's command.
func isOurs(g any) bool {
	o, ok := g.(*object)
	if !ok {
		return false
	}
	l, _ := o.vals["hooks"].([]any)
	if len(l) != 1 {
		return false
	}
	h, ok := l[0].(*object)
	return ok && h.vals["command"] == hookCommand
}
