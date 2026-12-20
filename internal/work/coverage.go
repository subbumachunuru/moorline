package work

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/subbumachunuru/moorline/internal/gitx"
)

// Coverage says how often tests ran each line, as far as a report knows.
type Coverage struct {
	files map[string]map[int]int // path as the report writes it -> line -> runs
	found map[string]string      // cache: our path -> the report's
}

// reports are where common tools leave their results.
var reports = []string{"coverage/lcov.info", "lcov.info", "coverage.out", "cover.out", "coverage.xml", "coverage/cobertura-coverage.xml",
	"target/site/jacoco/jacoco.xml", "build/reports/jacoco/test/jacocoTestReport.xml"}

// FindCoverage looks for a report that is newer than every changed file. An
// older one describes other code, so it is not used.
func FindCoverage(root string, changed []string) string {
	for _, r := range reports {
		st, err := os.Stat(filepath.Join(root, r))
		if err != nil {
			continue
		}
		fresh := true
		for _, f := range changed {
			if s, err := os.Stat(filepath.Join(root, f)); err == nil && s.ModTime().After(st.ModTime()) {
				fresh = false
				break
			}
		}
		if fresh {
			return filepath.Join(root, r)
		}
	}
	return ""
}

// ReadCoverage reads an lcov, Go, Cobertura or JaCoCo report.
func ReadCoverage(file string) (*Coverage, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	c := &Coverage{files: map[string]map[int]int{}, found: map[string]string{}}
	switch {
	case bytes.HasPrefix(b, []byte("mode:")):
		err = c.goProfile(b)
	case bytes.Contains(b[:min(len(b), 4096)], []byte("<")):
		err = c.xml(b)
	case bytes.Contains(b, []byte("SF:")):
		c.lcov(b)
	}
	if err == nil && len(c.files) == 0 {
		err = fmt.Errorf("it is not an lcov, Go, Cobertura or JaCoCo report")
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read coverage from %s: %w", file, err)
	}
	return c, nil
}

func (c *Coverage) set(file string, line, runs int) {
	file = strings.ReplaceAll(file, "\\", "/")
	if c.files[file] == nil {
		c.files[file] = map[int]int{}
	}
	c.files[file][line] = max(c.files[file][line], runs)
}

func (c *Coverage) lcov(b []byte) {
	file := ""
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "SF:") {
			file = l[3:]
		} else if strings.HasPrefix(l, "DA:") {
			f := strings.Split(l[3:], ",")
			if len(f) >= 2 {
				n, err1 := strconv.Atoi(f[0])
				runs, err2 := strconv.Atoi(f[1])
				if err1 == nil && err2 == nil {
					c.set(file, n, runs)
				}
			}
		}
	}
}

func (c *Coverage) goProfile(b []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		// path/file.go:12.30,15.2 3 1
		l := sc.Text()
		i := strings.LastIndexByte(l, ':')
		f := strings.Fields(l[i+1:])
		if i < 0 || len(f) != 3 {
			continue
		}
		from, to, _ := strings.Cut(f[0], ",")
		a, err1 := strconv.Atoi(strings.Split(from, ".")[0])
		z, err2 := strconv.Atoi(strings.Split(to, ".")[0])
		runs, err3 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || err3 != nil || z-a > 100000 {
			continue
		}
		for n := a; n <= z; n++ {
			c.set(l[:i], n, runs)
		}
	}
	return sc.Err()
}

func (c *Coverage) xml(b []byte) error {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	file, pkg := "", ""
	for {
		t, err := d.Token()
		if err != nil {
			if len(c.files) > 0 || err.Error() == "EOF" {
				return nil
			}
			return err
		}
		e, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		at := map[string]string{}
		for _, a := range e.Attr {
			at[a.Name.Local] = a.Value
		}
		switch e.Name.Local {
		case "package":
			pkg = at["name"]
		case "class":
			if at["filename"] != "" { // Cobertura
				file = at["filename"]
			}
		case "sourcefile": // JaCoCo
			file = pkg + "/" + at["name"]
		case "line":
			n, err := strconv.Atoi(at["number"] + at["nr"])
			runs, err2 := strconv.Atoi(at["hits"] + at["ci"])
			if err == nil && err2 == nil && file != "" {
				c.set(file, n, runs)
			}
		}
	}
}

// lines finds the report's entry for a file. Reports write paths in many
// ways: absolute, from a source folder, or with the module's name in front.
func (c *Coverage) lines(path string) map[int]int {
	if name, ok := c.found[path]; ok {
		return c.files[name]
	}
	best, length := "", 0
	for name := range c.files {
		// A bare file name, such as index.js, could be any file of that name.
		if name == path || strings.HasSuffix(name, "/"+path) || strings.Contains(name, "/") && strings.HasSuffix(path, "/"+name) {
			if n := min(len(name), len(path)); n > length || n == length && name < best {
				best, length = name, n
			}
		}
	}
	c.found[path] = best
	return c.files[best]
}

// uncovered lists added lines between from and to that no test ran.
func (c *Coverage) uncovered(path string, from, to int, added []gitx.Line) string {
	if c == nil {
		return ""
	}
	m := c.lines(path)
	var out []string
	a, z := 0, 0
	flush := func() {
		if a > 0 && a == z {
			out = append(out, fmt.Sprintf("L%d", a))
		} else if a > 0 {
			out = append(out, fmt.Sprintf("L%d-%d", a, z))
		}
		a, z = 0, 0
	}
	for _, l := range added {
		runs, known := m[l.N]
		if l.N < from || l.N > to || !known || runs > 0 {
			continue
		}
		if a == 0 || l.N != z+1 {
			flush()
			a = l.N
		}
		z = l.N
	}
	flush()
	return strings.Join(out, ", ")
}
