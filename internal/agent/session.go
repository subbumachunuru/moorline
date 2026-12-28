// Package agent connects moorline to coding agents: hooks, an MCP server and
// the installer.
package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/work"
)

// session remembers what one agent session has been told, so that nothing is
// repeated and no context is wasted.
type session struct {
	work.Seen
	Told  map[string]bool `json:"told"`
	Since int64           `json:"since"` // when this memory began, in nanoseconds
	path  string
}

// resetFile marks when an agent last lost what it had been told. Every
// session that began before then forgets the code and notes it was sent:
// sending something twice costs a little, while leaving out what the agent
// cannot see costs the answer.
const resetFile = "reset"

func sessionDir(r *gitx.Repo) string { return filepath.Join(r.StateDir(), "sessions") }

func forgetAll(r *gitx.Repo) {
	if os.MkdirAll(sessionDir(r), 0o755) == nil {
		os.WriteFile(filepath.Join(sessionDir(r), resetFile), []byte(strconv.FormatInt(time.Now().UnixNano(), 10)), 0o644)
	}
}

func openSession(r *gitx.Repo, id string) *session {
	sum := sha256.Sum256([]byte(id))
	s := &session{path: filepath.Join(sessionDir(r), hex.EncodeToString(sum[:8])+".json")}
	if b, err := os.ReadFile(s.path); err == nil && json.Unmarshal(b, s) != nil {
		s = &session{path: s.path} // half-written: start again
	}
	if b, err := os.ReadFile(filepath.Join(sessionDir(r), resetFile)); err == nil {
		if at, err := strconv.ParseInt(string(b), 10, 64); err == nil && s.Since <= at {
			s.Seen, s.Since = work.Seen{}, 0
		}
	}
	if s.Since == 0 {
		s.Since = time.Now().UnixNano()
	}
	if s.Notes == nil {
		s.Notes = map[string]bool{}
	}
	if s.Told == nil {
		s.Told = map[string]bool{}
	}
	return s
}

func (s *session) save() {
	dir := filepath.Dir(s.path)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	if b, err := json.Marshal(s); err == nil {
		os.WriteFile(s.path, b, 0o644)
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 14*24*time.Hour {
			os.Remove(f)
		}
	}
}

// Session is what an agent's session has been given, kept between commands.
type Session struct{ s *session }

// OpenSession finds a session by the id the agent gives it. An empty id is no
// session: everything is then sent every time.
func OpenSession(r *gitx.Repo, id string) *Session {
	if id == "" {
		return &Session{}
	}
	return &Session{openSession(r, id)}
}

// Seen is nil when there is no session.
func (s *Session) Seen() *work.Seen {
	if s.s == nil {
		return nil
	}
	return &s.s.Seen
}

func (s *Session) Save() {
	if s.s != nil {
		s.s.save()
	}
}

// ReadCode answers a request with code, and remembers what it printed. With
// fresh set it prints everything again, and remembers nothing: a subagent
// asks that way, and its parent, which has the same session, sees none of it.
func ReadCode(p *work.Project, request string, budget int, id string, fresh bool) string {
	if fresh {
		return p.Read(request, budget, nil).Text
	}
	s := OpenSession(p.Repo, id)
	r := p.Read(request, budget, s.Seen())
	if seen := s.Seen(); seen != nil {
		seen.AddCode(r)
		s.Save()
	}
	return r.Text
}
