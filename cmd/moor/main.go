// Command moor is moorline's command line.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/agent"
	"github.com/subbumachunuru/moorline/internal/evalx"
	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/notes"
	"github.com/subbumachunuru/moorline/internal/view"
	"github.com/subbumachunuru/moorline/internal/work"
)

// version is set by the release build.
var version = "dev"

const usage = `moor: a code map for AI agents, read from your code and git history

Find your way
  moor context "<request>"     the files, symbols and notes that matter for a request
  moor show <Symbol|path>      one definition, who uses it, and its notes
  moor impact <Symbol|path>    what a change would reach, and the tests to run
  moor overview                the shape of the project

Finish the change
  moor check                   broken rules, missed callers, copied code, stale notes
  moor peers                   other branches and worktrees changing the same code

Keep what the code cannot say
  moor note add --type decision|rule|gotcha|concept --title "..." [--anchor path#Symbol]
  moor note list | show <id> | verify <id> | rm <id>

Set up
  moor init                    create .moor/ and connect agents found here
  moor install [agents]        connect claude, agents, cursor, gemini, copilot (or all)
  moor uninstall [agents]      undo install
  moor mcp                     run the MCP server over stdio

Look closer
  moor eval                    score moorline on this repo's own history
  moor view                    write an interactive map and print where it is
  moor version

Add --json to context, impact, check and peers for machines, and -h for a command's options.
`

// errFindings makes check exit with 1 without printing more.
var errFindings = errors.New("")

func main() {
	index.Version = buildVersion()
	err := run(os.Args[1:], os.Stdout)
	if err != nil {
		if err != errFindings && !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "moor:", err)
		}
		if err == errFindings {
			os.Exit(1)
		}
		os.Exit(2)
	}
}

// buildVersion also identifies local builds, so each one gets its own cache.
func buildVersion() string {
	if version != "dev" {
		return version
	}
	v := version
	if exe, err := os.Executable(); err == nil {
		if st, err := os.Stat(exe); err == nil {
			v = fmt.Sprintf("dev-%d", st.ModTime().Unix())
		}
	}
	if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") {
		return bi.Main.Version
	}
	return v
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ", ") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// parse accepts options before and after the arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(pos, rest...), nil
		}
		pos, args = append(pos, rest[0]), rest[1:]
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, usage)
		return nil
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet("moor "+cmd, flag.ContinueOnError)
	switch cmd {
	case "version", "--version":
		fmt.Fprintln(out, index.Version)
		return nil
	case "mcp":
		return agent.Serve(".", os.Stdin, out)
	case "hook":
		if err := agent.Hook(os.Stdin, out); err != nil && os.Getenv("MOOR_DEBUG") != "" {
			fmt.Fprintln(os.Stderr, "moor hook:", err)
		}
		return nil
	case "context":
		budget := fs.Int("budget", 1500, "most tokens to print")
		asJSON := fs.Bool("json", false, "print JSON")
		pos, err := parse(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return errors.New(`say what you need, for example: moor context "let users cancel an order"`)
		}
		p, err := open()
		if err != nil {
			return err
		}
		c := p.Context(strings.Join(pos, " "), *budget, nil)
		if *asJSON {
			return printJSON(out, map[string]any{"files": list(c.Files), "notes": list(c.Notes), "text": c.Text})
		}
		if c.Text == "" {
			fmt.Fprintln(out, "Nothing in this project matches those words.")
			return nil
		}
		fmt.Fprint(out, c.Text)
		return nil
	case "show":
		pos, err := parse(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return errors.New("name a symbol or a file")
		}
		p, err := open()
		if err != nil {
			return err
		}
		for _, t := range pos {
			s, err := p.Show(p.local(t))
			if err != nil {
				return err
			}
			fmt.Fprint(out, s)
		}
		return nil
	case "impact":
		depth := fs.Int("depth", 2, "how many steps of callers to follow")
		asJSON := fs.Bool("json", false, "print JSON")
		pos, err := parse(fs, args)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return errors.New("name a symbol or a file")
		}
		p, err := open()
		if err != nil {
			return err
		}
		for i := range pos {
			pos[i] = p.local(pos[i])
		}
		im, err := p.Impact(pos, *depth)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(out, im)
		}
		fmt.Fprint(out, im.Text())
		return nil
	case "check":
		base := fs.String("base", "", "revision to compare with (default: where this branch left the main branch)")
		strict := fs.Bool("strict", false, "fail on warnings too")
		asJSON := fs.Bool("json", false, "print JSON")
		if _, err := parse(fs, args); err != nil {
			return err
		}
		p, err := open()
		if err != nil {
			return err
		}
		from, err := work.Base(p.Repo, *base)
		if err != nil {
			return err
		}
		found, err := p.Check(from, "")
		if err != nil {
			return err
		}
		fail := false
		for _, f := range found {
			fail = fail || f.Level == "error" || (*strict && f.Level == "warn")
		}
		if *asJSON {
			if found == nil {
				found = []work.Finding{}
			}
			if err := printJSON(out, found); err != nil {
				return err
			}
		} else {
			for _, f := range found {
				fmt.Fprintln(out, f)
			}
			if len(found) == 0 {
				fmt.Fprintf(out, "Nothing to fix in the changes since %.9s.\n", from)
			}
		}
		if fail {
			return errFindings
		}
		return nil
	case "peers":
		asJSON := fs.Bool("json", false, "print JSON")
		if _, err := parse(fs, args); err != nil {
			return err
		}
		p, err := open()
		if err != nil {
			return err
		}
		peers, err := p.Peers()
		if err != nil {
			return err
		}
		if *asJSON {
			if peers == nil {
				peers = []work.Peer{}
			}
			return printJSON(out, peers)
		}
		if len(peers) == 0 {
			fmt.Fprintln(out, "No other branch or worktree touches what this one changes.")
			return nil
		}
		fmt.Fprint(out, agent.PeersText(peers, 20))
		return nil
	case "overview":
		if _, err := parse(fs, args); err != nil {
			return err
		}
		p, err := open()
		if err != nil {
			return err
		}
		overview(p, out)
		return nil
	case "note":
		return note(args, out)
	case "init":
		return initRepo(out)
	case "install", "uninstall":
		pos, err := parse(fs, args)
		if err != nil {
			return err
		}
		r, err := gitx.Open(".")
		if err != nil {
			return err
		}
		return install(r.Root, pos, cmd == "uninstall", out)
	case "eval":
		n := fs.Int("n", 100, "how many past commits to test")
		skip := fs.Int("skip", 0, "leave out the newest commits")
		misses := fs.Bool("misses", false, "list commits where nothing right was found")
		if _, err := parse(fs, args); err != nil {
			return err
		}
		return eval(*n, *skip, *misses, out)
	case "view":
		to := fs.String("o", "", "where to write the page (default: inside .git)")
		if _, err := parse(fs, args); err != nil {
			return err
		}
		p, err := open()
		if err != nil {
			return err
		}
		page, err := view.Page(p.Project)
		if err != nil {
			return err
		}
		if *to == "" {
			*to = filepath.Join(p.Repo.StateDir(), "map.html")
		}
		if err := os.MkdirAll(filepath.Dir(*to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(*to, []byte(page), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(out, *to)
		return nil
	}
	return fmt.Errorf("unknown command %q. Run moor help", cmd)
}

type project struct{ *work.Project }

func open() (project, error) {
	p, err := work.Open(".")
	if err != nil {
		return project{}, err
	}
	for _, e := range p.NoteErrs {
		fmt.Fprintln(os.Stderr, "moor: skipped a note:", e)
	}
	return project{p}, nil
}

// local turns a path typed in a subfolder into one from the root.
func (p project) local(t string) string {
	f, sym, has := strings.Cut(t, "#")
	abs, err := filepath.Abs(f)
	if err != nil {
		return t
	}
	if _, err := os.Stat(abs); err != nil {
		return t
	}
	if x, err := filepath.EvalSymlinks(abs); err == nil {
		abs = x
	}
	root := p.Repo.Root
	if x, err := filepath.EvalSymlinks(root); err == nil {
		root = x
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return t
	}
	rel = filepath.ToSlash(rel)
	if has {
		rel += "#" + sym
	}
	return rel
}

func list(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func printJSON(out io.Writer, v any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

func overview(p project, out io.Writer) {
	ix := p.Ix
	langs, dirs := map[string]int{}, map[string]int{}
	type f struct {
		path           string
		users, commits int
	}
	var fs []f
	for i, x := range ix.Files {
		if x.Lang == "text" || x.Test {
			continue
		}
		langs[x.Lang] += x.Lines
		d := filepath.ToSlash(filepath.Dir(x.Path))
		if parts := strings.Split(d, "/"); len(parts) > 2 {
			d = strings.Join(parts[:2], "/")
		}
		dirs[d]++
		fs = append(fs, f{x.Path, len(ix.Users[i]), ix.Hist.Commits[x.Path]})
	}
	fmt.Fprintf(out, "%s: %d files, %d symbols, %d notes\n", filepath.Base(p.Repo.Root), len(ix.Files), len(ix.Syms), len(p.Notes))
	fmt.Fprintf(out, "Lines of code: %s\n", counts(langs, 6))
	fmt.Fprintf(out, "Code files in: %s\n", counts(dirs, 10))
	sort.SliceStable(fs, func(a, b int) bool { return fs[a].users > fs[b].users })
	fmt.Fprintln(out, "Most used:")
	for _, x := range fs[:min(8, len(fs))] {
		if x.users > 0 {
			fmt.Fprintf(out, "  %s (%d files use it)\n", x.path, x.users)
		}
	}
	sort.SliceStable(fs, func(a, b int) bool { return fs[a].commits > fs[b].commits })
	fmt.Fprintln(out, "Most changed:")
	for _, x := range fs[:min(5, len(fs))] {
		if x.commits > 0 {
			fmt.Fprintf(out, "  %s (%d commits)\n", x.path, x.commits)
		}
	}
	if stale := p.StaleNotes(); len(stale) > 0 {
		fmt.Fprintln(out, "Notes to look at:")
		for _, h := range stale {
			fmt.Fprintf(out, "  %s: %s\n", h.Note.ID, h.State)
		}
	}
}

func counts(m map[string]int, n int) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return m[ks[i]] > m[ks[j]] || m[ks[i]] == m[ks[j]] && ks[i] < ks[j] })
	var out []string
	for i, k := range ks {
		if i == n {
			out = append(out, fmt.Sprintf("and %d more", len(ks)-n))
			break
		}
		out = append(out, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(out, ", ")
}

func note(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("use: moor note add, list, show, verify or rm")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("moor note "+sub, flag.ContinueOnError)
	n := &notes.Note{}
	var anchors, terms, on, forbid multi
	if sub == "add" {
		fs.StringVar(&n.ID, "id", "", "note id (default: made from the title)")
		fs.StringVar(&n.Type, "type", "decision", "decision, rule, gotcha or concept")
		fs.StringVar(&n.Title, "title", "", "one short sentence")
		fs.StringVar(&n.Body, "body", "", "the why; use - to read it from stdin")
		fs.StringVar(&n.Severity, "severity", "warn", "warn, or error to make moor check fail")
		fs.Var(&anchors, "anchor", "path or path#Symbol this is about (repeatable)")
		fs.Var((*multi)(&n.Scope), "scope", "path glob a rule covers (repeatable)")
		fs.Var(&terms, "term", "another word people use for this (repeatable)")
		fs.Var(&on, "on", "show it for every bugfix, or always")
		fs.Var(&forbid, "forbid", "regular expression that added lines in scope must not match (repeatable)")
		fs.Var((*multi)(&n.Require), "require", "path or glob that must change when the scope changes (repeatable)")
	}
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	p, err := open()
	if err != nil {
		return err
	}
	if sub != "add" && sub != "list" && len(pos) == 0 {
		return errors.New("name a note: moor note list shows them")
	}
	switch sub {
	case "add":
		if len(pos) > 0 {
			return fmt.Errorf("unexpected %q: put titles with spaces in quotes", pos[0])
		}
		if n.Body == "-" {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			n.Body = string(b)
		}
		n.Terms, n.On = terms, on
		for _, a := range anchors {
			n.Anchors = append(n.Anchors, notes.Anchor{Target: p.local(a)})
		}
		// Parsing the written form checks it the way a later read will.
		text := n.String()
		for _, f := range forbid {
			text = strings.Replace(text, "\n---\n", "\nforbid: "+strings.ReplaceAll(f, "\n", " ")+"\n---\n", 1)
		}
		if n.ID == "" {
			n.ID = notes.Slug(n.Title)
		}
		if n.Title == "" {
			return errors.New("a note needs a --title")
		}
		checked, err := notes.Parse(n.ID, text)
		if err != nil {
			return err
		}
		if err := agent.Remember(p.Project, checked); err != nil {
			return err
		}
		fmt.Fprintf(out, "Saved %s/%s.md\n", notes.Dir, checked.ID)
	case "list":
		if len(p.Notes) == 0 {
			fmt.Fprintln(out, "No notes yet. Add one with moor note add.")
		}
		for _, n := range p.Notes {
			fmt.Fprintf(out, "%-9s %-17s %s: %s\n", n.Type, n.State(p.Ix), n.ID, n.Title)
		}
	case "show":
		for _, id := range pos {
			var found *notes.Note
			for _, n := range p.Notes {
				if n.ID == id {
					found = n
				}
			}
			if found == nil {
				return fmt.Errorf("there is no note %q", id)
			}
			fmt.Fprint(out, found)
			for _, a := range found.Anchors {
				st, at := a.Check(p.Ix)
				if at != "" {
					at = " to " + at
				}
				fmt.Fprintf(out, "\n%s: %s%s", a.Target, st, at)
			}
			fmt.Fprintln(out)
		}
	case "verify":
		for _, id := range pos {
			if err := agent.Verify(p.Project, id); err != nil {
				return err
			}
			fmt.Fprintln(out, "Verified", id)
		}
	case "rm":
		for _, id := range pos {
			if err := notes.Remove(p.Repo.Root, id); err != nil {
				return err
			}
			fmt.Fprintln(out, "Removed", id)
		}
	default:
		return fmt.Errorf("unknown: moor note %s", sub)
	}
	return nil
}

func initRepo(out io.Writer) error {
	r, err := gitx.Open(".")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(r.Root, filepath.FromSlash(notes.Dir)), 0o755); err != nil {
		return err
	}
	readme := filepath.Join(r.Root, filepath.FromSlash(notes.Dir), "README.md")
	if _, err := os.Stat(readme); os.IsNotExist(err) {
		if err := os.WriteFile(readme, []byte(notesReadme), 0o644); err != nil {
			return err
		}
	}
	found := []string{"agents"}
	for name, mark := range map[string]string{"claude": ".claude", "cursor": ".cursor", "gemini": ".gemini", "copilot": ".github/copilot-instructions.md"} {
		if _, err := os.Stat(filepath.Join(r.Root, mark)); err == nil {
			found = append(found, name)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Root, "CLAUDE.md")); err == nil && !has(found, "claude") {
		found = append(found, "claude")
	}
	sort.Strings(found)
	if err := install(r.Root, found, false, out); err != nil {
		return err
	}
	p, err := open()
	if err != nil {
		return err
	}
	fmt.Fprintln(out)
	overview(p, out)
	fmt.Fprintln(out, "\nOther agents: moor install claude|cursor|gemini|copilot|all")
	return nil
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

const notesReadme = `# Project notes

Decisions, rules and traps that the code cannot say, one per file. Agents see the ones that fit their task.

Add one with "moor note add". Each anchor line holds a fingerprint of the code the note is about. When that code changes, moorline marks the note as unchecked until someone runs "moor note verify <id>".
`

func install(root string, names []string, remove bool, out io.Writer) error {
	if len(names) == 1 && strings.Contains(names[0], ",") {
		names = strings.Split(names[0], ",")
	}
	if len(names) == 0 || has(names, "all") {
		names = agent.TargetNames
	}
	wrote, err := agent.Install(root, names, remove)
	verb := "Updated"
	if remove {
		verb = "Cleaned"
	}
	for _, f := range wrote {
		fmt.Fprintln(out, verb, f)
	}
	if err == nil && len(wrote) == 0 {
		fmt.Fprintln(out, "Nothing to change.")
	}
	return err
}

func eval(n, skip int, misses bool, out io.Writer) error {
	r, err := gitx.Open(".")
	if err != nil {
		return err
	}
	res, err := evalx.Run(r, n, skip)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%d past commits, up to %d files. Question: the commit message. Answer: the code it changed.\n\n", res.Commits, res.Files)
	fmt.Fprintf(out, "%-30s %9s %9s %9s %6s\n", "", "in top 5", "in top 10", "any in 5", "MRR")
	for _, s := range res.Scores {
		fmt.Fprintf(out, "%-30s %8.0f%% %8.0f%% %8.0f%% %6.2f\n", s.Name, s.Recall5*100, s.Recall10*100, s.AnyIn5*100, s.MRR)
	}
	if misses && len(res.Worst) > 0 {
		fmt.Fprintln(out, "\nNothing right in the top ten for:")
		for _, w := range res.Worst {
			fmt.Fprintln(out, "  "+w)
		}
	}
	return nil
}
