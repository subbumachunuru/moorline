package evalx

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/index"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// Mistake says how many planted mistakes of one kind were seen.
type Mistake struct {
	Name          string
	Seen, Planted int
	Missed        []string
}

// planter makes one mistake on line i of a file, or returns nil. It works on
// plain text, not on moorline's own parser, so that it cannot share its blind
// spots.
type planter struct {
	name  string
	plant func(l []string, i int) []string
	lang  string // "" for all
}

var (
	ifRE     = regexp.MustCompile(`^(\s*)if\b.*(\{|:)\s*$`)
	exitRE   = regexp.MustCompile(`^\s*(return|throw|raise|continue|break|panic)\b`)
	pyTestRE = regexp.MustCompile(`^\s*(if|elif|while|return)\b.*[:)\w]$`)
	errIfRE  = regexp.MustCompile(`^\s*if err != nil \{\s*$`)
	catchRE  = regexp.MustCompile(`^(\s*)(\} catch\b.*\{|except\b.*:)\s*$`)
	commentR = regexp.MustCompile(`^\s*(//|#|\*|/\*|"""|''')`)
)

func cut(l []string, from, to int, put ...string) []string {
	out := append([]string(nil), l[:from]...)
	return append(append(out, put...), l[to:]...)
}

func swap(from, to string) func([]string, int) []string {
	return func(l []string, i int) []string {
		if commentR.MatchString(l[i]) || strings.Count(l[i], from) != 1 || strings.ContainsAny(l[i][:strings.Index(l[i], from)], "\"'`/") {
			return nil
		}
		return cut(l, i, i+1, strings.Replace(l[i], from, to, 1))
	}
}

// block finds the line after an indented block that opens on line i.
func block(l []string, i int) int {
	in := len(l[i]) - len(strings.TrimLeft(l[i], " \t"))
	j := i + 1
	for j < len(l) && (strings.TrimSpace(l[j]) == "" || len(l[j])-len(strings.TrimLeft(l[j], " \t")) > in) {
		j++
	}
	return j
}

var planters = []planter{
	{"early exit removed", func(l []string, i int) []string {
		if !ifRE.MatchString(l[i]) || errIfRE.MatchString(l[i]) || strings.Contains(l[i], ":=") || i+3 >= len(l) || !exitRE.MatchString(l[i+1]) {
			return nil
		}
		j := block(l, i)
		if j != i+2 || strings.Contains(l[j], "else") || strings.Contains(l[j], "elif") {
			return nil
		}
		if strings.HasSuffix(strings.TrimSpace(l[i]), "{") {
			if strings.TrimSpace(l[j]) != "}" {
				return nil
			}
			j++
		}
		return cut(l, i, j)
	}, ""},
	{">= became >", swap(" >= ", " > "), ""},
	{"< became <=", swap(" < ", " <= "), ""},
	{"== became !=", swap(" == ", " != "), ""},
	{"&& became ||", swap(" && ", " || "), ""},
	{"and became or", func(l []string, i int) []string {
		if !pyTestRE.MatchString(l[i]) {
			return nil
		}
		return swap(" and ", " or ")(l, i)
	}, "python"},
	{"error check removed (Go)", func(l []string, i int) []string {
		if !errIfRE.MatchString(l[i]) || block(l, i) != i+2 || i+2 >= len(l) || strings.TrimSpace(l[i+2]) != "}" {
			return nil
		}
		return cut(l, i, i+3)
	}, ""},
	{"errors swallowed", func(l []string, i int) []string {
		if !catchRE.MatchString(l[i]) {
			return nil
		}
		j := block(l, i)
		if body := strings.TrimSpace(strings.Join(l[i+1:j], "")); body == "" || body == "pass" || strings.HasPrefix(body, "//") {
			return nil
		}
		if strings.HasPrefix(strings.TrimSpace(l[i]), "except") {
			return cut(l, i+1, j, strings.Repeat(" ", len(l[i])-len(strings.TrimLeft(l[i], " "))+4)+"pass")
		}
		return cut(l, i+1, j)
	}, ""},
	{"await dropped", func(l []string, i int) []string {
		if s := strings.TrimSpace(l[i]); !strings.HasPrefix(s, "await ") && !strings.Contains(s, "= await ") {
			return nil
		}
		return swap("await ", "")(l, i)
	}, ""},
}

// Mistakes plants up to max mistakes of each kind into the code at HEAD, one
// at a time, and counts those that the comparison of the two versions sees.
func Mistakes(r *gitx.Repo, max int) ([]Mistake, error) {
	tree, err := r.Tree("HEAD")
	if err != nil {
		return nil, err
	}
	var ids []string
	var files []gitx.Entry
	for _, e := range tree {
		if code(e.Path) {
			ids, files = append(ids, e.Blob), append(files, e)
		}
	}
	blobs, err := r.Blobs(ids)
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(a, b int) bool { return files[a].Blob < files[b].Blob }) // a fixed shuffle
	var out []Mistake
	for _, pl := range planters {
		m := Mistake{Name: pl.name}
		for _, f := range files {
			src := blobs[f.Blob]
			if len(src) > 200<<10 || pl.lang != "" && lang.Detect(f.Path) != pl.lang {
				continue
			}
			lines, here := strings.Split(string(src), "\n"), 0
			for i := 0; i < len(lines) && here < 3 && m.Planted < max; i++ { // a few per file, for variety
				bad := pl.plant(lines, i)
				if bad == nil {
					continue
				}
				here++
				m.Planted++
				v := lang.NewVersions(map[string][]byte{f.Path: src}, map[string][]byte{f.Path: []byte(strings.Join(bad, "\n"))}, nil)
				if len(v.Edits(f.Path)) > 0 {
					m.Seen++
				} else {
					m.Missed = append(m.Missed, f.Path+": "+strings.TrimSpace(lines[i]))
				}
			}
		}
		if m.Planted > 0 {
			out = append(out, m)
		}
	}
	return out, nil
}

// Undone takes real bug fixes from the history and undoes them, one at a
// time, as if somebody made the same mistake again. Unlike planted mistakes,
// these were not chosen to suit the checks.
func Undone(r *gitx.Repo, max int) (*Mistake, error) {
	log, err := r.Log("HEAD", index.HistoryDepth)
	if err != nil {
		return nil, err
	}
	m := &Mistake{Name: "real bug fix undone"}
	for _, c := range log {
		if m.Planted == max {
			break
		}
		var files []string
		for _, f := range c.Files {
			if code(f) {
				files = append(files, f)
			}
		}
		if c.Parent == "" || !index.IsFix(c.Subject) || len(files) == 0 || len(files) > 5 {
			continue
		}
		var names []string
		for _, f := range files {
			names = append(names, c.Parent+":"+f, c.Hash+":"+f)
		}
		blobs, err := r.Blobs(names)
		if err != nil {
			return nil, err
		}
		good, bad := map[string][]byte{}, map[string][]byte{}
		for _, f := range files {
			a, b := blobs[c.Parent+":"+f], blobs[c.Hash+":"+f]
			if a != nil && b != nil {
				bad[f], good[f] = a, b
			}
		}
		if len(good) == 0 {
			continue
		}
		m.Planted++
		v, seen := lang.NewVersions(good, bad, nil), false
		for f := range good {
			seen = seen || len(v.Edits(f)) > 0
		}
		if seen {
			m.Seen++
		} else {
			m.Missed = append(m.Missed, fmt.Sprintf("%.9s %s", c.Hash, c.Subject))
		}
	}
	return m, nil
}
