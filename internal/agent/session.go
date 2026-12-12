// Package agent connects moorline to coding agents: hooks, an MCP server and
// the installer.
package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/subbumachunuru/moorline/internal/gitx"
)

// session remembers what one agent session has been told, so that nothing is
// repeated and no context is wasted.
type session struct {
	Notes map[string]bool `json:"notes"`
	Told  map[string]bool `json:"told"`
	path  string
}

func openSession(r *gitx.Repo, id string) *session {
	sum := sha256.Sum256([]byte(id))
	s := &session{path: filepath.Join(r.StateDir(), "sessions", hex.EncodeToString(sum[:8])+".json")}
	if b, err := os.ReadFile(s.path); err == nil {
		json.Unmarshal(b, s)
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
