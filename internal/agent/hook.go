package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
	"github.com/subbumachunuru/moorline/internal/work"
)

const promptBudget = 900

type hookInput struct {
	Session    string `json:"session_id"`
	Cwd        string `json:"cwd"`
	Event      string `json:"hook_event_name"`
	Source     string `json:"source"`
	Prompt     string `json:"prompt"`
	StopActive bool   `json:"stop_hook_active"`
	ToolInput  struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
}

// Hook answers one Claude Code hook event. Whatever goes wrong, it must not
// get in the way of the session, so callers ignore the error unless debugging.
func Hook(in io.Reader, out io.Writer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("hook: %v", r)
		}
	}()
	var h hookInput
	if err := json.NewDecoder(in).Decode(&h); err != nil {
		return err
	}
	if h.Cwd == "" {
		h.Cwd = "."
	}
	switch h.Event {
	case "SessionStart":
		return h.start(out)
	case "UserPromptSubmit":
		return h.prompt(out)
	case "PostToolUse":
		return h.edited(out)
	case "Stop":
		return h.stop(out)
	}
	return nil
}

func tell(out io.Writer, event, text string) error {
	if text == "" {
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]string{"hookEventName": event, "additionalContext": text},
	})
}

func (h *hookInput) start(out io.Writer) error {
	p, err := work.Open(h.Cwd)
	if err != nil {
		return err
	}
	s := openSession(p.Repo, h.Session)
	if h.Source == "compact" || h.Source == "clear" {
		// The agent no longer has what it was told, so it may be told again.
		s.Notes, s.Told = map[string]bool{}, map[string]bool{}
		s.save()
	}
	var b strings.Builder
	if peers, err := p.Peers(); err == nil && len(peers) > 0 {
		b.WriteString("[moorline] Other work touches the same code as this branch:\n" + PeersText(peers, 6))
	}
	return tell(out, h.Event, b.String())
}

func (h *hookInput) prompt(out io.Writer) error {
	// "yes", "go on" and slash commands say nothing about code.
	if strings.HasPrefix(h.Prompt, "/") || len(lang.Words(h.Prompt)) < 3 {
		return nil
	}
	q := h.Prompt
	if r := []rune(q); len(r) > 4000 {
		q = string(r[:4000])
	}
	p, err := work.Open(h.Cwd)
	if err != nil {
		return err
	}
	s := openSession(p.Repo, h.Session)
	c := p.Context(q, promptBudget, s.Notes)
	if c.Text == "" {
		return nil
	}
	for _, n := range c.Notes {
		s.Notes[n] = true
	}
	s.save()
	return tell(out, h.Event, "[moorline] Possible starting points for this request. Ignore them if they do not fit.\n"+c.Text)
}

func (h *hookInput) edited(out io.Writer) error {
	if h.ToolInput.FilePath == "" {
		return nil
	}
	p, err := work.Open(h.Cwd)
	if err != nil {
		return err
	}
	rel, ok := relative(p.Repo, h.Cwd, h.ToolInput.FilePath)
	if !ok {
		return nil
	}
	base, err := work.Base(p.Repo, "")
	if err != nil {
		return err
	}
	fs, err := p.Check(base, rel)
	if err != nil {
		return err
	}
	s := openSession(p.Repo, h.Session)
	var b strings.Builder
	for _, f := range fs {
		if f.Level == "info" || s.Told[f.Key()] {
			continue
		}
		s.Told[f.Key()] = true
		b.WriteString(f.String() + "\n")
	}
	if b.Len() == 0 {
		return nil
	}
	s.save()
	return tell(out, h.Event, "[moorline] About this edit:\n"+b.String())
}

// stop holds the agent back only for broken "error" rules, and only once for
// each set of them, so it can never loop.
func (h *hookInput) stop(out io.Writer) error {
	if h.StopActive {
		return nil
	}
	p, err := work.Open(h.Cwd)
	if err != nil {
		return err
	}
	base, err := work.Base(p.Repo, "")
	if err != nil {
		return err
	}
	fs, err := p.Check(base, "")
	if err != nil {
		return err
	}
	s := openSession(p.Repo, h.Session)
	var b strings.Builder
	for _, f := range fs {
		if f.Level != "error" || s.Told["stop|"+f.Key()] {
			continue
		}
		s.Told["stop|"+f.Key()] = true
		b.WriteString(f.String() + "\n")
	}
	if b.Len() == 0 {
		return nil
	}
	s.save()
	return json.NewEncoder(out).Encode(map[string]string{
		"decision": "block",
		"reason":   "[moorline] This change breaks project rules. Fix them, or explain to the user why they do not apply:\n" + b.String(),
	})
}

func relative(r *gitx.Repo, cwd, p string) (string, bool) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	root := r.Root
	if x, err := filepath.EvalSymlinks(root); err == nil {
		root = x
	}
	if x, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		p = filepath.Join(x, filepath.Base(p))
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// PeersText renders peers with at most max links each.
func PeersText(peers []work.Peer, max int) string {
	var b strings.Builder
	for _, pr := range peers {
		b.WriteString(pr.Name + "\n")
		for i, l := range pr.Links {
			if i == max {
				fmt.Fprintf(&b, "  and %d more\n", len(pr.Links)-max)
				break
			}
			b.WriteString("  " + l + "\n")
		}
	}
	return b.String()
}
